package dynamo

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func item(t *testing.T, src string) Item {
	t.Helper()
	var it Item
	if err := json.Unmarshal([]byte(src), &it); err != nil {
		t.Fatalf("%s: %v", src, err)
	}
	return it
}

func TestNumberOrder(t *testing.T) {
	// 書いた順が、大きさの順
	nums := []string{"-1e10", "-100.5", "-100", "-99", "-10", "-9", "-1.5", "-1", "-0.01", "-0.001", "0", "1e-100", "0.001", "0.01", "1", "1.5", "9", "10", "99", "100", "100.5", "1e10", "9.9e125"}
	var prev []byte
	for i, n := range nums {
		v, err := normalizeNumber(n)
		if err != nil {
			t.Fatal(n, err)
		}
		k := sortKey(Value{Type: "N", Str: v})
		if i > 0 && bytes.Compare(prev, k) >= 0 {
			t.Errorf("%s が %s より後ろにならない", n, nums[i-1])
		}
		prev = k
	}
	for in, want := range map[string]string{"1.500": "1.5", "-0": "0", "+007": "7", "1E3": "1000", "12e-4": "0.0012", ".5": "0.5"} {
		if got, err := normalizeNumber(in); got != want || err != nil {
			t.Errorf("%s = %s %v", in, got, err)
		}
	}
	for _, bad := range []string{"", "a", "1e", "1e9999999999", "--1", "1.2.3", "1e127", strings.Repeat("1", 39), "0x10", "Inf"} {
		if got, err := normalizeNumber(bad); err == nil {
			t.Errorf("%q が通った: %s", bad, got)
		}
	}
	if got, err := addNumbers("0.1", "0.2", false); got != "0.3" || err != nil {
		t.Error(got, err)
	}
	if got, _ := addNumbers("5", "7.25", true); got != "-2.25" {
		t.Error(got)
	}
}

func TestValueJSON(t *testing.T) {
	src := `{"M":{"a":{"L":[{"S":"x"},{"N":"1.50"},{"NULL":true},{"BOOL":false}]},"b":{"B":"AQI="},"bs":{"BS":["Ag==","AQ=="]},"ns":{"NS":["2","1"]}}}`
	var v, again Value
	if err := json.Unmarshal([]byte(src), &v); err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(v)
	if err != nil || json.Unmarshal(b, &again) != nil || !equal(v, again) || v.Map["a"].List[1].Str != "1.5" {
		t.Fatalf("%s %v", b, err)
	}
	for _, bad := range []string{`{}`, `{"S":"a","N":"1"}`, `{"S":1}`, `{"N":1}`, `{"N":"x"}`, `{"SS":[]}`, `{"SS":["a","a"]}`, `{"NS":["1","1.0"]}`, `{"X":"a"}`, `{"NULL":false}`,
		strings.Repeat(`{"L":[`, 40) + strings.Repeat(`]}`, 40)} {
		if json.Unmarshal([]byte(bad), &v) == nil {
			t.Errorf("%s が通った", bad)
		}
	}
}

func TestCondition(t *testing.T) {
	it := item(t, `{"id":{"S":"o1"},"n":{"N":"10"},"tags":{"SS":["a","b"]},"m":{"M":{"list":{"L":[{"N":"1"},{"S":"two"}]}}},"status":{"S":"open"}}`)
	names := map[string]string{"#s": "status"}
	vals := Item{":open": {Type: "S", Str: "open"}, ":nine": {Type: "N", Str: "9"}, ":ten": {Type: "N", Str: "10"}, ":a": {Type: "S", Str: "a"}, ":two": {Type: "S", Str: "two"}, ":o": {Type: "S", Str: "o"}, ":ss": {Type: "S", Str: "SS"}}
	for src, want := range map[string]bool{
		"#s = :open":                      true,
		"#s <> :open":                     false,
		"n > :nine AND n <= :ten":         true,
		"n > :a":                          false, // 型が違えば、比べられない
		"missing <> :a":                   true,
		"missing = :a":                    false,
		"attribute_exists(m.list[1])":     true,
		"attribute_not_exists(m.list[2])": true,
		"contains(tags, :a) and not contains(id, :a)": true,
		"begins_with(id, :o)":                         true,
		"attribute_type(tags, :ss)":                   true,
		"m.list[1] = :two":                            true,
		"n BETWEEN :nine AND :ten AND #s = :open":     true,
		"id IN (:a, :open) OR #s IN (:a, :open)":      true,
		"size(tags) < :nine":                          true,
		"#s = :a OR #s = :open AND n = :nine":         false, // AND が先
		"(#s = :a OR #s = :open) AND n = :ten":        true,
	} {
		c, err := ParseCondition("ConditionExpression", src, NewScope(names, vals))
		if err != nil {
			t.Errorf("%s: %v", src, err)
		} else if got := c.Match(it); got != want {
			t.Errorf("%s = %v", src, got)
		}
	}
	for _, bad := range []string{"", "id", "id =", "id = :none", "#x = :a", "id = :a extra", "(id = :a", "begins_with(id)", "attribute_exists(:a)", "id ; :a", "id BETWEEN :a", "1id = :a", strings.Repeat("(", 200) + "id = :a" + strings.Repeat(")", 200)} {
		if _, err := ParseCondition("ConditionExpression", bad, NewScope(names, vals)); err == nil {
			t.Errorf("%q が通った", bad)
		}
	}
	s := NewScope(names, Item{":open": vals[":open"], ":a": vals[":a"]})
	if _, err := ParseCondition("FilterExpression", "#s = :open", s); err != nil || s.Unused() == nil {
		t.Error("使っていない値を見つけられない", err)
	}
}

func TestUpdate(t *testing.T) {
	src := `{"id":{"S":"o1"},"n":{"N":"10"},"tags":{"SS":["a","b"]},"l":{"L":[{"N":"0"},{"N":"1"},{"N":"2"},{"N":"3"}]},"m":{"M":{"x":{"N":"1"}}}}`
	it := item(t, src)
	vals := Item{":one": {Type: "N", Str: "1"}, ":l": {Type: "L", List: []Value{{Type: "S", Str: "z"}}}, ":b": {Type: "SS", Set: []string{"b"}}, ":c": {Type: "SS", Set: []string{"c"}}, ":ab": {Type: "SS", Set: []string{"a", "b"}}, ":s": {Type: "S", Str: "s"}}
	for expr, want := range map[string]string{
		"SET n = n + :one, old = n REMOVE m.x":                                                `{"id":{"S":"o1"},"n":{"N":"11"},"old":{"N":"10"},"tags":{"SS":["a","b"]},"l":{"L":[{"N":"0"},{"N":"1"},{"N":"2"},{"N":"3"}]},"m":{"M":{}}}`,
		"remove l[0], l[2] set l[9] = :s, m.y = :s":                                           `{"id":{"S":"o1"},"n":{"N":"10"},"tags":{"SS":["a","b"]},"l":{"L":[{"N":"1"},{"N":"3"},{"S":"s"}]},"m":{"M":{"x":{"N":"1"},"y":{"S":"s"}}}}`,
		"ADD tags :c, hits :one DELETE l2 :b REMOVE l, m":                                     `{"id":{"S":"o1"},"n":{"N":"10"},"hits":{"N":"1"},"tags":{"SS":["a","b","c"]}}`,
		"DELETE tags :ab SET l = list_append(:l, :l) REMOVE m, n":                             `{"id":{"S":"o1"},"l":{"L":[{"S":"z"},{"S":"z"}]}}`,
		"SET c = if_not_exists(c, :one) + :one, n = if_not_exists(n, :one) REMOVE l, m, tags": `{"id":{"S":"o1"},"n":{"N":"10"},"c":{"N":"2"}}`,
	} {
		u, err := ParseUpdate(expr, NewScope(nil, vals))
		if err != nil {
			t.Errorf("%s: %v", expr, err)
			continue
		}
		got, err := u.Apply(it)
		if err != nil || !equal(Value{Type: "M", Map: got}, Value{Type: "M", Map: item(t, want)}) {
			b, _ := json.Marshal(got)
			t.Errorf("%s\n got %s %v\nwant %s", expr, b, err, want)
		}
		if !equal(Value{Type: "M", Map: it}, Value{Type: "M", Map: item(t, src)}) {
			t.Fatalf("%s が元の項目を変えた", expr)
		}
	}
	for _, bad := range []string{"", "SET", "SET n", "SET n = :none", "SET n = :one SET id = :s", "SET m = :one, m.x = :one", "ADD n :s", "DELETE n :one", "SET n = size(id)", "DROP n", "REMOVE n,"} {
		if _, err := ParseUpdate(bad, NewScope(nil, vals)); err == nil {
			t.Errorf("%q が通った", bad)
		}
	}
	for _, bad := range []string{"SET a.b = :one", "SET n = missing", "SET n = id + :one", "ADD id :one", "SET l = list_append(l, :one)"} {
		u, err := ParseUpdate(bad, NewScope(nil, vals))
		if err != nil {
			t.Errorf("%s: %v", bad, err)
		} else if _, err := u.Apply(it); err == nil {
			t.Errorf("%q を更新できた", bad)
		}
	}
}

func TestProjection(t *testing.T) {
	it := item(t, `{"id":{"S":"o1"},"n":{"N":"10"},"m":{"M":{"x":{"N":"1"},"y":{"N":"2"},"l":{"L":[{"N":"0"},{"N":"1"}]}}}}`)
	f, err := ParseProjection("id, m.x, m.l[1], none", NewScope(nil, nil))
	if err != nil {
		t.Fatal(err)
	}
	if got := f(it); !equal(Value{Type: "M", Map: got}, Value{Type: "M", Map: item(t, `{"id":{"S":"o1"},"m":{"M":{"x":{"N":"1"},"l":{"L":[{"N":"1"}]}}}}`)}) {
		b, _ := json.Marshal(got)
		t.Errorf("%s", b)
	}
}
