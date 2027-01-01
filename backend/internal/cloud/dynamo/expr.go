package dynamo

import (
	"bytes"
	"maps"
	"slices"
	"strconv"
	"strings"
)

const (
	maxExpression = 4096
	maxNesting    = 100
)

// step は属性への道筋の 1 段（名前か、リストの番号）
type step struct {
	name  string
	index int
	list  bool
}

type path []step

// Names・Values は ExpressionAttributeNames・Values。Scope は 1 つのリクエストの式で使ったものを数える
type Scope struct {
	Names              map[string]string
	Values             map[string]Value
	usedName, usedVals map[string]bool
}

func NewScope(names map[string]string, values map[string]Value) *Scope {
	return &Scope{Names: names, Values: values, usedName: map[string]bool{}, usedVals: map[string]bool{}}
}

// Unused は、渡したのに使われなかった名前や値（書き間違いなので、DynamoDB と同じく断る）
func (s *Scope) Unused() error {
	for n := range s.Names {
		if !s.usedName[n] {
			return invalidf("Value provided in ExpressionAttributeNames unused in expressions: keys: {%s}", n)
		}
	}
	for n := range s.Values {
		if !s.usedVals[n] {
			return invalidf("Value provided in ExpressionAttributeValues unused in expressions: keys: {%s}", n)
		}
	}
	return nil
}

type parser struct {
	kind   string
	tokens []string
	pos    int
	depth  int
	scope  *Scope
}

func isWord(c byte) bool {
	return 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' || c == '_'
}

func newParser(kind, src string, scope *Scope) (*parser, error) {
	p := &parser{kind: kind, scope: scope}
	if strings.TrimSpace(src) == "" {
		return nil, invalidf("Invalid %s: The expression can not be empty", kind)
	}
	if len(src) > maxExpression {
		return nil, invalidf("Invalid %s: Expression size has exceeded the maximum allowed size", kind)
	}
	for i := 0; i < len(src); {
		c := src[i]
		switch {
		case strings.IndexByte(" \t\r\n", c) >= 0:
			i++
		case isWord(c) || (c == '#' || c == ':') && i+1 < len(src) && isWord(src[i+1]):
			j := i + 1
			for j < len(src) && isWord(src[j]) {
				j++
			}
			p.tokens = append(p.tokens, src[i:j])
			i = j
		case i+1 < len(src) && slices.Contains([]string{"<>", "<=", ">="}, src[i:i+2]):
			p.tokens = append(p.tokens, src[i:i+2])
			i += 2
		case strings.IndexByte("()[].,=<>+-", c) >= 0:
			p.tokens = append(p.tokens, src[i:i+1])
			i++
		default:
			return nil, invalidf("Invalid %s: Syntax error; token: %q", kind, string(c))
		}
	}
	return p, nil
}

func (p *parser) peek() string {
	if p.pos < len(p.tokens) {
		return p.tokens[p.pos]
	}
	return ""
}

func (p *parser) next() string {
	t := p.peek()
	p.pos++
	return t
}

// word は次が予約語 w なら読み進める（大文字小文字は区別しない）
func (p *parser) word(w string) bool {
	if strings.EqualFold(p.peek(), w) {
		p.pos++
		return true
	}
	return false
}

func (p *parser) fail() error {
	t := p.peek()
	if t == "" {
		t = "<EOF>"
	}
	return invalidf("Invalid %s: Syntax error; token: %q", p.kind, t)
}

func (p *parser) expect(t string) error {
	if !p.word(t) {
		return p.fail()
	}
	return nil
}

func (p *parser) path() (path, error) {
	name := func() (string, error) {
		t := p.peek()
		if t == "" || !isWord(t[0]) && t[0] != '#' || '0' <= t[0] && t[0] <= '9' {
			return "", p.fail()
		}
		p.pos++
		if t[0] != '#' {
			return t, nil
		}
		n, ok := p.scope.Names[t]
		if !ok {
			return "", invalidf("Invalid %s: An expression attribute name used in the document path is not defined; attribute name: %s", p.kind, t)
		}
		p.scope.usedName[t] = true
		return n, nil
	}
	n, err := name()
	if err != nil {
		return nil, err
	}
	out := path{{name: n}}
	for len(out) <= maxDepth {
		switch {
		case p.word("."):
			if n, err = name(); err != nil {
				return nil, err
			}
			out = append(out, step{name: n})
		case p.word("["):
			i, err := strconv.Atoi(p.peek())
			if err != nil || i < 0 {
				return nil, p.fail()
			}
			p.pos++
			if err := p.expect("]"); err != nil {
				return nil, err
			}
			out = append(out, step{index: i, list: true})
		default:
			return out, nil
		}
	}
	return nil, invalidf("Invalid %s: The document path has too many nesting elements", p.kind)
}

func (p path) get(it Item) (Value, bool) {
	cur := Value{Type: "M", Map: it}
	for _, s := range p {
		if s.list {
			if cur.Type != "L" || s.index >= len(cur.List) {
				return Value{}, false
			}
			cur = cur.List[s.index]
			continue
		}
		if cur.Type != "M" {
			return Value{}, false
		}
		next, ok := cur.Map[s.name]
		if !ok {
			return Value{}, false
		}
		cur = next
	}
	return cur, true
}

// operand は値を出すもの。ok が false なら、その属性がない
type operand struct {
	path    path
	literal *Value
	size    bool
}

func (o operand) eval(it Item) (Value, bool) {
	if o.literal != nil {
		return *o.literal, true
	}
	v, ok := o.path.get(it)
	if !ok || !o.size {
		return v, ok
	}
	n := 0
	switch v.Type {
	case "S":
		n = len(v.Str)
	case "B":
		n = len(v.Bin)
	case "L":
		n = len(v.List)
	case "M":
		n = len(v.Map)
	case "SS", "NS", "BS":
		n = len(v.Set)
	default:
		return Value{}, false
	}
	return Value{Type: "N", Str: strconv.Itoa(n)}, true
}

func (p *parser) value() (*Value, error) {
	t := p.next()
	v, ok := p.scope.Values[t]
	if !ok {
		return nil, invalidf("Invalid %s: An expression attribute value used in expression is not defined; attribute value: %s", p.kind, t)
	}
	p.scope.usedVals[t] = true
	return &v, nil
}

func (p *parser) call(name string) bool {
	if p.pos+1 < len(p.tokens) && p.tokens[p.pos] == name && p.tokens[p.pos+1] == "(" {
		p.pos += 2
		return true
	}
	return false
}

func (p *parser) operand() (operand, error) {
	if strings.HasPrefix(p.peek(), ":") {
		v, err := p.value()
		return operand{literal: v}, err
	}
	if p.call("size") {
		at, err := p.path()
		if err != nil {
			return operand{}, err
		}
		return operand{path: at, size: true}, p.expect(")")
	}
	at, err := p.path()
	return operand{path: at}, err
}

// cond は条件の木の節。op は AND・OR・NOT・比較・BETWEEN・IN・関数の名前
type cond struct {
	op   string
	kids []*cond
	args []operand
}

// ParseCondition は ConditionExpression・FilterExpression・KeyConditionExpression を読む
func ParseCondition(kind, src string, scope *Scope) (*cond, error) {
	p, err := newParser(kind, src, scope)
	if err != nil {
		return nil, err
	}
	c, err := p.or()
	if err == nil && p.pos < len(p.tokens) {
		err = p.fail()
	}
	return c, err
}

func (p *parser) or() (*cond, error)  { return p.chain("OR", p.and) }
func (p *parser) and() (*cond, error) { return p.chain("AND", p.not) }

func (p *parser) chain(op string, next func() (*cond, error)) (*cond, error) {
	c, err := next()
	if err != nil {
		return nil, err
	}
	for p.word(op) {
		right, err := next()
		if err != nil {
			return nil, err
		}
		c = &cond{op: op, kids: []*cond{c, right}}
	}
	return c, nil
}

func (p *parser) not() (*cond, error) {
	if p.depth++; p.depth > maxNesting {
		return nil, invalidf("Invalid %s: The expression is nested too deeply", p.kind)
	}
	defer func() { p.depth-- }()
	if p.word("NOT") {
		c, err := p.not()
		return &cond{op: "NOT", kids: []*cond{c}}, err
	}
	return p.primary()
}

var conditionFuncs = map[string]int{"attribute_exists": 1, "attribute_not_exists": 1, "attribute_type": 2, "begins_with": 2, "contains": 2}

func (p *parser) primary() (*cond, error) {
	if p.word("(") {
		c, err := p.or()
		if err != nil {
			return nil, err
		}
		return c, p.expect(")")
	}
	for name, n := range conditionFuncs {
		if !p.call(name) {
			continue
		}
		c := &cond{op: name}
		for i := range n {
			if i > 0 {
				if err := p.expect(","); err != nil {
					return nil, err
				}
			}
			o, err := p.operand()
			if err != nil {
				return nil, err
			}
			c.args = append(c.args, o)
		}
		if c.args[0].path == nil || c.args[0].size {
			return nil, invalidf("Invalid %s: Operator or function requires a document path; operator or function: %s", p.kind, name)
		}
		return c, p.expect(")")
	}
	left, err := p.operand()
	if err != nil {
		return nil, err
	}
	c := &cond{args: []operand{left}}
	add := func() error {
		o, err := p.operand()
		c.args = append(c.args, o)
		return err
	}
	switch {
	case p.word("BETWEEN"):
		c.op = "BETWEEN"
		if err := add(); err != nil {
			return nil, err
		}
		if err := p.expect("AND"); err != nil {
			return nil, err
		}
		return c, add()
	case p.word("IN"):
		c.op = "IN"
		if err := p.expect("("); err != nil {
			return nil, err
		}
		for {
			if err := add(); err != nil {
				return nil, err
			}
			if !p.word(",") {
				break
			}
		}
		if len(c.args) > 101 {
			return nil, invalidf("Invalid %s: The IN operator is provided with too many operands", p.kind)
		}
		return c, p.expect(")")
	case slices.Contains([]string{"=", "<>", "<", "<=", ">", ">="}, p.peek()):
		c.op = p.next()
		return c, add()
	}
	return nil, p.fail()
}

// Match は項目が条件に合うか
func (c *cond) Match(it Item) bool {
	switch c.op {
	case "AND":
		return c.kids[0].Match(it) && c.kids[1].Match(it)
	case "OR":
		return c.kids[0].Match(it) || c.kids[1].Match(it)
	case "NOT":
		return !c.kids[0].Match(it)
	}
	vals, ok := make([]Value, len(c.args)), make([]bool, len(c.args))
	for i, a := range c.args {
		vals[i], ok[i] = a.eval(it)
	}
	cmp := func(a, b int, test func(int) bool) bool {
		n, same := compare(vals[a], vals[b])
		return ok[a] && ok[b] && same && test(n)
	}
	eq := func(a, b int) bool { return ok[a] && ok[b] && equal(vals[a], vals[b]) }
	switch c.op {
	case "attribute_exists":
		return ok[0]
	case "attribute_not_exists":
		return !ok[0]
	case "attribute_type":
		return ok[0] && ok[1] && vals[0].Type == vals[1].Str
	case "begins_with":
		if !ok[0] || !ok[1] || vals[0].Type != vals[1].Type {
			return false
		}
		return vals[0].Type == "S" && strings.HasPrefix(vals[0].Str, vals[1].Str) || vals[0].Type == "B" && bytes.HasPrefix(vals[0].Bin, vals[1].Bin)
	case "contains":
		return ok[0] && ok[1] && contains(vals[0], vals[1])
	case "=":
		return eq(0, 1)
	case "<>":
		return !eq(0, 1)
	case "<":
		return cmp(0, 1, func(n int) bool { return n < 0 })
	case "<=":
		return cmp(0, 1, func(n int) bool { return n <= 0 })
	case ">":
		return cmp(0, 1, func(n int) bool { return n > 0 })
	case ">=":
		return cmp(0, 1, func(n int) bool { return n >= 0 })
	case "BETWEEN":
		return cmp(0, 1, func(n int) bool { return n >= 0 }) && cmp(0, 2, func(n int) bool { return n <= 0 })
	case "IN":
		for i := 1; i < len(vals); i++ {
			if eq(0, i) {
				return true
			}
		}
	}
	return false
}

func contains(v, want Value) bool {
	switch v.Type {
	case "S":
		return want.Type == "S" && strings.Contains(v.Str, want.Str)
	case "B":
		return want.Type == "B" && bytes.Contains(v.Bin, want.Bin)
	case "L":
		return slices.ContainsFunc(v.List, func(e Value) bool { return equal(e, want) })
	case "SS", "NS":
		return want.Type == v.Type[:1] && slices.Contains(v.Set, want.Str)
	case "BS":
		return want.Type == "B" && slices.Contains(v.Set, string(want.Bin))
	}
	return false
}

// ---- 更新 ----

type action struct {
	verb string
	path path
	// value は SET の右辺。ADD・DELETE は literal だけ
	value func(Item) (Value, error)
}

// Update は UpdateExpression
type Update struct{ actions []action }

func overlaps(a, b path) bool {
	for i := range min(len(a), len(b)) {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func ParseUpdate(src string, scope *Scope) (*Update, error) {
	const kind = "UpdateExpression"
	p, err := newParser(kind, src, scope)
	if err != nil {
		return nil, err
	}
	u := &Update{}
	seen := map[string]bool{}
	for p.pos < len(p.tokens) {
		verb := strings.ToUpper(p.next())
		if !slices.Contains([]string{"SET", "REMOVE", "ADD", "DELETE"}, verb) {
			p.pos--
			return nil, p.fail()
		}
		if seen[verb] {
			return nil, invalidf("Invalid %s: The %q section can only be used once in an update expression", kind, verb)
		}
		seen[verb] = true
		for {
			a := action{verb: verb}
			if a.path, err = p.path(); err != nil {
				return nil, err
			}
			switch verb {
			case "SET":
				if err := p.expect("="); err != nil {
					return nil, err
				}
				if a.value, err = p.setValue(); err != nil {
					return nil, err
				}
			case "ADD", "DELETE":
				v, err := p.value()
				if err != nil {
					return nil, err
				}
				set := strings.HasSuffix(v.Type, "S") && len(v.Type) == 2
				if !set && (verb == "DELETE" || v.Type != "N") {
					return nil, invalidf("Invalid %s: Incorrect operand type for operator or function; operator: %s, operand type: %s", kind, verb, v.Type)
				}
				a.value = func(Item) (Value, error) { return *v, nil }
			}
			for _, b := range u.actions {
				if overlaps(a.path, b.path) {
					return nil, invalidf("Invalid %s: Two document paths overlap with each other; must remove or rewrite one of these paths", kind)
				}
			}
			u.actions = append(u.actions, a)
			if !p.word(",") {
				break
			}
		}
	}
	return u, nil
}

// setValue は SET の右辺: 値、値 + 値、値 - 値
func (p *parser) setValue() (func(Item) (Value, error), error) {
	left, err := p.setOperand()
	if err != nil {
		return nil, err
	}
	sub := p.peek() == "-"
	if !p.word("+") && !p.word("-") {
		return left, nil
	}
	right, err := p.setOperand()
	if err != nil {
		return nil, err
	}
	return func(it Item) (Value, error) {
		a, err := left(it)
		if err != nil {
			return a, err
		}
		b, err := right(it)
		if err != nil {
			return b, err
		}
		if a.Type != "N" || b.Type != "N" {
			return Value{}, invalidf("An operand in the update expression has an incorrect data type")
		}
		n, err := addNumbers(a.Str, b.Str, sub)
		return Value{Type: "N", Str: n}, err
	}, nil
}

func (p *parser) setOperand() (func(Item) (Value, error), error) {
	if p.depth++; p.depth > maxNesting {
		return nil, invalidf("Invalid %s: The expression is nested too deeply", p.kind)
	}
	defer func() { p.depth-- }()
	switch {
	case p.call("if_not_exists"):
		at, err := p.path()
		if err != nil {
			return nil, err
		}
		if err := p.expect(","); err != nil {
			return nil, err
		}
		other, err := p.setOperand()
		if err != nil {
			return nil, err
		}
		return func(it Item) (Value, error) {
			if v, ok := at.get(it); ok {
				return v, nil
			}
			return other(it)
		}, p.expect(")")
	case p.call("list_append"):
		a, err := p.setOperand()
		if err != nil {
			return nil, err
		}
		if err := p.expect(","); err != nil {
			return nil, err
		}
		b, err := p.setOperand()
		if err != nil {
			return nil, err
		}
		return func(it Item) (Value, error) {
			x, err := a(it)
			if err != nil {
				return x, err
			}
			y, err := b(it)
			if err != nil {
				return y, err
			}
			if x.Type != "L" || y.Type != "L" {
				return Value{}, invalidf("An operand in the update expression has an incorrect data type")
			}
			return Value{Type: "L", List: slices.Concat(x.List, y.List)}, nil
		}, p.expect(")")
	}
	o, err := p.operand()
	if err != nil {
		return nil, err
	}
	if o.size {
		return nil, invalidf("Invalid %s: The function is not allowed in an update expression; function: size", p.kind)
	}
	return func(it Item) (Value, error) {
		v, ok := o.eval(it)
		if !ok {
			return v, invalidf("The provided expression refers to an attribute that does not exist in the item")
		}
		return v, nil
	}, nil
}

func clone(v Value) Value {
	v.Bin, v.Set, v.List = slices.Clone(v.Bin), slices.Clone(v.Set), slices.Clone(v.List)
	for i := range v.List {
		v.List[i] = clone(v.List[i])
	}
	if v.Map != nil {
		v.Map = cloneItem(v.Map)
	}
	return v
}

func cloneItem(it Item) Item {
	out := make(Item, len(it))
	for k, v := range it {
		out[k] = clone(v)
	}
	return out
}

// write は path の場所を書き換える。remove なら消す。途中の入れ物がなければエラー
func write(cur Value, at path, v Value, remove bool) (Value, error) {
	s, rest := at[0], at[1:]
	missing := invalidf("The document path provided in the update expression is invalid for update")
	if s.list {
		if cur.Type != "L" {
			return cur, missing
		}
		if s.index >= len(cur.List) {
			if len(rest) > 0 {
				return cur, missing
			}
			if !remove {
				cur.List = append(cur.List, v)
			}
			return cur, nil
		}
		if len(rest) == 0 && remove {
			cur.List = slices.Delete(cur.List, s.index, s.index+1)
			return cur, nil
		}
		if len(rest) > 0 {
			var err error
			if v, err = write(cur.List[s.index], rest, v, remove); err != nil {
				return cur, err
			}
		}
		cur.List[s.index] = v
		return cur, nil
	}
	if cur.Type != "M" {
		return cur, missing
	}
	if len(rest) > 0 {
		next, ok := cur.Map[s.name]
		if !ok {
			return cur, missing
		}
		var err error
		if v, err = write(next, rest, v, remove); err != nil {
			return cur, err
		}
	} else if remove {
		delete(cur.Map, s.name)
		return cur, nil
	}
	cur.Map[s.name] = v
	return cur, nil
}

// Apply は更新した新しい項目を返す（元の項目は変えない）。右辺は、どれも更新する前の項目で計算する
func (u *Update) Apply(it Item) (Item, error) {
	type change struct {
		path   path
		value  Value
		remove bool
	}
	var sets, removes []change
	for _, a := range u.actions {
		if a.verb == "REMOVE" {
			removes = append(removes, change{path: a.path, remove: true})
			continue
		}
		v, err := a.value(it)
		if err != nil {
			return nil, err
		}
		if a.verb == "SET" {
			sets = append(sets, change{path: a.path, value: clone(v)})
			continue
		}
		old, ok := a.path.get(it)
		if !ok {
			if a.verb == "ADD" {
				sets = append(sets, change{path: a.path, value: v})
			}
			continue
		}
		if old.Type != v.Type {
			return nil, invalidf("An operand in the update expression has an incorrect data type")
		}
		if v.Type == "N" {
			n, err := addNumbers(old.Str, v.Str, false)
			if err != nil {
				return nil, err
			}
			sets = append(sets, change{path: a.path, value: Value{Type: "N", Str: n}})
			continue
		}
		set := map[string]bool{}
		for _, s := range old.Set {
			set[s] = true
		}
		for _, s := range v.Set {
			if a.verb == "ADD" {
				set[s] = true
			} else {
				delete(set, s)
			}
		}
		// 空の集合は置けないので、属性ごと消す
		if len(set) == 0 {
			removes = append(removes, change{path: a.path, remove: true})
			continue
		}
		sets = append(sets, change{path: a.path, value: Value{Type: v.Type, Set: slices.Sorted(maps.Keys(set))}})
	}
	// リストの要素は後ろから消す（前から消すと、番号がずれる）
	slices.SortStableFunc(removes, func(a, b change) int {
		for i := range min(len(a.path), len(b.path)) {
			if a.path[i].list && b.path[i].list && a.path[i].index != b.path[i].index {
				return b.path[i].index - a.path[i].index
			}
		}
		return 0
	})
	// 番号の大きい書き込みは末尾に足すので、小さい順にする
	slices.SortStableFunc(sets, func(a, b change) int {
		return a.path[len(a.path)-1].index - b.path[len(b.path)-1].index
	})
	cur := Value{Type: "M", Map: cloneItem(it)}
	var err error
	for _, c := range append(sets, removes...) {
		if cur, err = write(cur, c.path, c.value, c.remove); err != nil {
			return nil, err
		}
	}
	return cur.Map, nil
}

// Changed は更新した属性だけを取り出す（ReturnValues の UPDATED_OLD・UPDATED_NEW）
func (u *Update) Changed(it Item) Item {
	out := Item{}
	for _, a := range u.actions {
		if v, ok := it[a.path[0].name]; ok {
			out[a.path[0].name] = v
		}
	}
	return out
}

// Touches は、この名前の属性を変えるか（キーは変えられない）
func (u *Update) Touches(name string) bool {
	return slices.ContainsFunc(u.actions, func(a action) bool { return a.path[0].name == name })
}

// ParseProjection は ProjectionExpression を読む
func ParseProjection(src string, scope *Scope) (func(Item) Item, error) {
	p, err := newParser("ProjectionExpression", src, scope)
	if err != nil {
		return nil, err
	}
	var paths []path
	for {
		at, err := p.path()
		if err != nil {
			return nil, err
		}
		paths = append(paths, at)
		if !p.word(",") {
			break
		}
	}
	if p.pos < len(p.tokens) {
		return nil, p.fail()
	}
	return func(it Item) Item {
		out := Value{Type: "M", Map: Item{}}
		for _, at := range paths {
			if v, ok := at.get(it); ok {
				project(&out, at, v)
			}
		}
		return out.Map
	}, nil
}

// project は入れ物を作りながら、取り出した値を同じ場所に置く（リストは詰める）
func project(cur *Value, at path, v Value) {
	s := at[0]
	child := Value{Type: "M", Map: Item{}}
	if len(at) > 1 && at[1].list {
		child = Value{Type: "L"}
	}
	if s.list {
		if len(at) > 1 {
			project(&child, at[1:], v)
			v = child
		}
		cur.List = append(cur.List, v)
		return
	}
	if len(at) > 1 {
		if old, ok := cur.Map[s.name]; ok {
			child = old
		}
		project(&child, at[1:], v)
		v = child
	}
	cur.Map[s.name] = v
}
