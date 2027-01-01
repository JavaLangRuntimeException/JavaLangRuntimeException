// Package dynamo は taramanji cloud のキーと値のデータベース（AWS の DynamoDB にあたる）。
// 通信は DynamoDB と同じ JSON プロトコルなので、AWS の SDK がそのまま使える。中身は共有の PostgreSQL に置く。
package dynamo

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math/big"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Error は SDK に返すエラー（Code は DynamoDB の例外の名前）
type Error struct {
	Code, Message string
	// Item は条件に合わなかった今の項目（ReturnValuesOnConditionCheckFailure）
	Item Item
}

func (e *Error) Error() string { return e.Code + ": " + e.Message }

func invalidf(format string, a ...any) *Error {
	return &Error{Code: "ValidationException", Message: fmt.Sprintf(format, a...)}
}

// Value は属性の値。Type は S・N・B・BOOL・NULL・L・M・SS・NS・BS
type Value struct {
	Type string
	// Str は S と N（N は正規化した 10 進の文字列）
	Str  string
	Bin  []byte
	Bool bool
	List []Value
	Map  map[string]Value
	// Set は SS・NS・BS の要素（BS は生のバイト列を文字列にしたもの）。並びをそろえてある
	Set []string
}

type Item = map[string]Value

const (
	maxDigits = 38
	maxDepth  = 32
)

// parseNumber は 10 進の数を、符号・数字・指数（0.d1d2… × 10^exp）に分ける。0 なら digits は空
func parseNumber(s string) (neg bool, digits string, exp int, err error) {
	bad := func() (bool, string, int, error) {
		return false, "", 0, invalidf("A value provided cannot be converted into a number")
	}
	if s == "" || len(s) > 400 {
		return bad()
	}
	if s[0] == '-' || s[0] == '+' {
		neg, s = s[0] == '-', s[1:]
	}
	if i := strings.IndexAny(s, "eE"); i >= 0 {
		if exp, err = strconv.Atoi(s[i+1:]); err != nil || exp > 1000 || exp < -1000 {
			return bad()
		}
		s = s[:i]
	}
	whole, frac, _ := strings.Cut(s, ".")
	if whole+frac == "" || strings.Trim(whole+frac, "0123456789") != "" {
		return bad()
	}
	exp += len(whole)
	digits = whole + frac
	trimmed := strings.TrimLeft(digits, "0")
	exp -= len(digits) - len(trimmed)
	if digits = strings.TrimRight(trimmed, "0"); digits == "" {
		return false, "", 0, nil
	}
	if len(digits) > maxDigits {
		return false, "", 0, invalidf("Attempting to store more than 38 significant digits in a Number")
	}
	if exp > 126 || exp < -129 {
		return false, "", 0, invalidf("Number overflow or underflow")
	}
	return neg, digits, exp, nil
}

func formatNumber(neg bool, digits string, exp int) string {
	if digits == "" {
		return "0"
	}
	var s string
	switch {
	case exp <= 0:
		s = "0." + strings.Repeat("0", -exp) + digits
	case exp >= len(digits):
		s = digits + strings.Repeat("0", exp-len(digits))
	default:
		s = digits[:exp] + "." + digits[exp:]
	}
	if neg {
		return "-" + s
	}
	return s
}

func normalizeNumber(s string) (string, error) {
	neg, d, e, err := parseNumber(s)
	return formatNumber(neg, d, e), err
}

// addNumbers は a + b（sub なら a - b）。正規化済みの数だけを渡す
func addNumbers(a, b string, sub bool) (string, error) {
	x, ok1 := new(big.Rat).SetString(a)
	y, ok2 := new(big.Rat).SetString(b)
	if !ok1 || !ok2 {
		return "", invalidf("A value provided cannot be converted into a number")
	}
	if sub {
		x.Sub(x, y)
	} else {
		x.Add(x, y)
	}
	// 小数は 129 + 38 桁までなので、10 進で必ず書き切れる
	return normalizeNumber(x.FloatString(170))
}

// sortKey は値を、バイト列の順が値の順になる形にする（キーの並べ替えと範囲の検索に使う）
func sortKey(v Value) []byte {
	switch v.Type {
	case "S":
		return []byte(v.Str)
	case "B":
		return v.Bin
	case "N":
		neg, d, e, _ := parseNumber(v.Str)
		if d == "" {
			return []byte{1}
		}
		e += 1000
		if !neg {
			return append([]byte{2, byte(e >> 8), byte(e)}, d...)
		}
		out := []byte{0, ^byte(e >> 8), ^byte(e)}
		for i := range len(d) {
			out = append(out, '0'+'9'-d[i])
		}
		return append(out, 0xff)
	}
	return nil
}

func (v Value) MarshalJSON() ([]byte, error) {
	var body any
	switch v.Type {
	case "S", "N":
		body = v.Str
	case "B":
		body = v.Bin
	case "BOOL":
		body = v.Bool
	case "NULL":
		body = true
	case "L":
		body = append([]Value{}, v.List...)
	case "M":
		body = v.Map
		if v.Map == nil {
			body = Item{}
		}
	case "SS", "NS":
		body = v.Set
	case "BS":
		out := make([][]byte, len(v.Set))
		for i, s := range v.Set {
			out[i] = []byte(s)
		}
		body = out
	default:
		return nil, fmt.Errorf("unknown attribute type %q", v.Type)
	}
	return json.Marshal(map[string]any{v.Type: body})
}

func (v *Value) UnmarshalJSON(b []byte) error { return v.decode(b, 0) }

func (v *Value) decode(b []byte, depth int) error {
	if depth > maxDepth {
		return invalidf("Nesting Levels have exceeded supported limits")
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(b, &raw); err != nil || len(raw) != 1 {
		return invalidf("Supplied AttributeValue must contain exactly one of the supported datatypes")
	}
	wrong := invalidf("Supplied AttributeValue has an invalid value")
	for t, body := range raw {
		*v = Value{Type: t}
		switch t {
		case "S":
			if json.Unmarshal(body, &v.Str) != nil || !utf8.ValidString(v.Str) {
				return wrong
			}
		case "N":
			var s string
			if json.Unmarshal(body, &s) != nil {
				return wrong
			}
			n, err := normalizeNumber(s)
			if err != nil {
				return err
			}
			v.Str = n
		case "B":
			if json.Unmarshal(body, &v.Bin) != nil {
				return wrong
			}
		case "BOOL":
			if json.Unmarshal(body, &v.Bool) != nil {
				return wrong
			}
		case "NULL":
			var b bool
			if json.Unmarshal(body, &b) != nil || !b {
				return wrong
			}
		case "L":
			var list []json.RawMessage
			if json.Unmarshal(body, &list) != nil {
				return wrong
			}
			v.List = make([]Value, len(list))
			for i := range list {
				if err := v.List[i].decode(list[i], depth+1); err != nil {
					return err
				}
			}
		case "M":
			var m map[string]json.RawMessage
			if json.Unmarshal(body, &m) != nil {
				return wrong
			}
			v.Map = make(Item, len(m))
			for k := range m {
				var e Value
				if err := e.decode(m[k], depth+1); err != nil {
					return err
				}
				v.Map[k] = e
			}
		case "SS", "NS", "BS":
			var set []string
			if json.Unmarshal(body, &set) != nil {
				return wrong
			}
			for i, s := range set {
				if t == "NS" {
					n, err := normalizeNumber(s)
					if err != nil {
						return err
					}
					set[i] = n
				} else if t == "BS" {
					raw, err := base64.StdEncoding.DecodeString(s)
					if err != nil {
						return wrong
					}
					set[i] = string(raw)
				}
			}
			slices.Sort(set)
			if len(set) == 0 || len(slices.Compact(slices.Clone(set))) != len(set) {
				return invalidf("An set may not be empty or contain duplicates")
			}
			v.Set = set
		default:
			return invalidf("Supplied AttributeValue is not one of the supported datatypes")
		}
	}
	return nil
}

func equal(a, b Value) bool {
	if a.Type != b.Type {
		return false
	}
	switch a.Type {
	case "S", "N":
		return a.Str == b.Str
	case "B":
		return bytes.Equal(a.Bin, b.Bin)
	case "BOOL":
		return a.Bool == b.Bool
	case "L":
		return slices.EqualFunc(a.List, b.List, equal)
	case "M":
		if len(a.Map) != len(b.Map) {
			return false
		}
		for k, x := range a.Map {
			if y, ok := b.Map[k]; !ok || !equal(x, y) {
				return false
			}
		}
		return true
	case "SS", "NS", "BS":
		return slices.Equal(a.Set, b.Set)
	}
	return true
}

// compare は大小（S・N・B で、型が同じときだけ ok）
func compare(a, b Value) (int, bool) {
	if a.Type != b.Type || a.Type != "S" && a.Type != "N" && a.Type != "B" {
		return 0, false
	}
	return bytes.Compare(sortKey(a), sortKey(b)), true
}

// size は DynamoDB の数え方に近い大きさ（項目の上限 400 KB と、1 回の応答 1 MB を測る）
func (v Value) size() int {
	n := 1
	switch v.Type {
	case "S":
		n = len(v.Str)
	case "N":
		n = len(v.Str)/2 + 1
	case "B":
		n = len(v.Bin)
	case "L":
		n = 3
		for _, e := range v.List {
			n += e.size() + 1
		}
	case "M":
		n = 3 + itemSize(v.Map) + len(v.Map)
	case "SS", "NS", "BS":
		n = 0
		for _, s := range v.Set {
			n += len(s)
		}
	}
	return n
}

func itemSize(it Item) int {
	n := 0
	for k, v := range it {
		n += len(k) + v.size()
	}
	return n
}
