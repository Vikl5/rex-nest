package jsonobj

import "testing"

func TestDecode(t *testing.T) {
	got, err := Decode([]byte(`{"b": 1, "a": {"x": [1, 2]}, "b": "two"}`))
	if err != nil {
		t.Fatal(err)
	}
	want := []Field{{"b", []byte(`1`)}, {"a", []byte(`{"x": [1, 2]}`)}, {"b", []byte(`"two"`)}}
	if len(got) != len(want) {
		t.Fatalf("got %d fields, want %d", len(got), len(want))
	}
	for i := range want {
		if got[i].Key != want[i].Key || string(got[i].Value) != string(want[i].Value) {
			t.Errorf("field %d = %s: %s, want %s: %s", i, got[i].Key, got[i].Value, want[i].Key, want[i].Value)
		}
	}
	for _, bad := range []string{``, `[1]`, `"x"`, `{"a": }`} {
		if _, err := Decode([]byte(bad)); err == nil {
			t.Errorf("Decode(%q) gave no error", bad)
		}
	}
}
