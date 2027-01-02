package history

import (
	"encoding/json"
	"errors"
	"math/rand"
	"reflect"
	"testing"
	"unicode/utf8"

	"github.com/colligo-go/scribo/internal/db"
	"github.com/colligo-go/scribo/internal/exitcode"
)

func text(raw string) db.Value { return db.Value{Raw: raw} }

var null = db.Value{IsNull: true}

func TestRecordKeyCanonicalForm(t *testing.T) {
	tests := []struct {
		name string
		key  db.Key
		want string
	}{
		{"spec example", db.Key{"replicate": text("1"), "accession": text("ENCFF001")}, `[["accession","ENCFF001"],["replicate","1"]]`},
		{"single field", db.Key{"sample": text("S1")}, `[["sample","S1"]]`},
		{"null is JSON null", db.Key{"sample": null}, `[["sample",null]]`},
		{"text null is a string", db.Key{"sample": text("null")}, `[["sample","null"]]`},
		{"empty text is empty string", db.Key{"sample": text("")}, `[["sample",""]]`},
		{"html is not escaped", db.Key{"a": text("<>&")}, `[["a","<>&"]]`},
		{"unicode outside the BMP", db.Key{"a": text("𝄞")}, `[["a","𝄞"]]`},
		{"names sorted bytewise", db.Key{"b": text("2"), "B": text("1"), "a": text("3")}, `[["B","1"],["a","3"],["b","2"]]`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := RecordKey(nil, test.key)
			if err != nil {
				t.Fatalf("RecordKey: %v", err)
			}
			if got != test.want {
				t.Errorf("got %s, want %s", got, test.want)
			}
		})
	}
}

func TestRecordKeyEscapingIsPinned(t *testing.T) {
	tests := []struct {
		name    string
		raw     string
		encoded string
	}{
		{"NUL", "\x00", `"\u0000"`},
		{"backspace", "\b", `"\b"`},
		{"form feed", "\f", `"\f"`},
		{"newline", "\n", `"\n"`},
		{"carriage return", "\r", `"\r"`},
		{"tab", "\t", `"\t"`},
		{"unit separator", "\x1f", `"\u001f"`},
		{"DEL is raw", "\x7f", "\"\x7f\""},
		{"quote", `"`, `"\""`},
		{"backslash", `\`, `"\\"`},
		{"slash is raw", "/", `"/"`},
		{"line separator", "\u2028", `"\u2028"`},
		{"paragraph separator", "\u2029", `"\u2029"`},
		{"latin is raw", "é", `"é"`},
		{"emoji is raw", "😀", `"😀"`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			asValue, err := RecordKey(nil, db.Key{"f": text(test.raw)})
			if err != nil {
				t.Fatalf("RecordKey: %v", err)
			}
			if want := `[["f",` + test.encoded + `]]`; asValue != want {
				t.Errorf("as value: got %q, want %q", asValue, want)
			}
			asName, err := RecordKey(nil, db.Key{test.raw: text("v")})
			if err != nil {
				t.Fatalf("RecordKey: %v", err)
			}
			if want := `[[` + test.encoded + `,"v"]]`; asName != want {
				t.Errorf("as name: got %q, want %q", asName, want)
			}
		})
	}
}

func TestRecordKeyIndependentOfInsertionOrder(t *testing.T) {
	names := []string{"delta", "alpha", "charlie", "bravo", "echo"}
	want := ""
	for round := 0; round < 50; round++ {
		key := db.Key{}
		for _, i := range rand.Perm(len(names)) {
			key[names[i]] = text(names[i] + "-value")
		}
		got, err := RecordKey(nil, key)
		if err != nil {
			t.Fatal(err)
		}
		if want == "" {
			want = got
		}
		if got != want {
			t.Fatalf("round %d: got %s, want %s", round, got, want)
		}
	}
}

func TestRecordKeyDifficultValuesDoNotCollide(t *testing.T) {
	keys := []db.Key{
		{"a": text("x,y")},
		{"a": text("x"), "y": text("")},
		{"a": text("x=y")},
		{"a": text("x"), "y": text("y")},
		{"a": text(`x"y`)},
		{"a": text(`x\"y`)},
		{"a": text("[x]")},
		{"a": text(`["x"]`)},
		{"a": text(`\`)},
		{"a": text(`\\`)},
		{"a": text("")},
		{"a": text("null")},
		{"a": null},
		{"a": text("1,b=2"), "b": text("")},
		{"a": text("1"), "b": text("2")},
		{"a": text("<>&")},
		{"a": text("<>" + "\\" + "u0026")},
	}
	seen := map[string]int{}
	for i, key := range keys {
		got, err := RecordKey(nil, key)
		if err != nil {
			t.Fatalf("key %d: %v", i, err)
		}
		if j, ok := seen[got]; ok {
			t.Errorf("keys %d and %d both give %s", j, i, got)
		}
		seen[got] = i
	}
}

func TestRecordKeyEmptyTextTypedNullAndNullAreDistinct(t *testing.T) {
	keys := []string{}
	for _, value := range []db.Value{text(""), text("null"), null} {
		got, err := RecordKey(nil, db.Key{"a": value})
		if err != nil {
			t.Fatal(err)
		}
		keys = append(keys, got)
	}
	if keys[0] == keys[1] || keys[1] == keys[2] || keys[0] == keys[2] {
		t.Errorf("keys not distinct: %v", keys)
	}
}

func TestRecordKeyRefusals(t *testing.T) {
	tests := []struct {
		name       string
		key        db.Key
		wantStatus int
		wantCode   string
	}{
		{"invalid UTF-8 value", db.Key{"a": text("\xff")}, exitcode.Data, exitcode.CodeInvalidValue},
		{"invalid UTF-8 name", db.Key{"\xff": text("x")}, exitcode.Data, exitcode.CodeInvalidValue},
		{"truncated sequence", db.Key{"a": text("\xe2\x82")}, exitcode.Data, exitcode.CodeInvalidValue},
		{"encoded surrogate", db.Key{"a": text("\xed\xa0\x80")}, exitcode.Data, exitcode.CodeInvalidValue},
		{"empty key", db.Key{}, exitcode.Usage, exitcode.CodeUsage},
		{"nil key", nil, exitcode.Usage, exitcode.CodeUsage},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := RecordKey(nil, test.key)
			if err == nil {
				t.Fatalf("got %q, want an error", got)
			}
			var domain *exitcode.Error
			if !errors.As(err, &domain) {
				t.Fatalf("error %v is not an *exitcode.Error", err)
			}
			if domain.Status != test.wantStatus || domain.Code != test.wantCode {
				t.Errorf("got status %d code %q, want %d %q", domain.Status, domain.Code, test.wantStatus, test.wantCode)
			}
		})
	}
}

func TestRecordKeyNullIgnoresRaw(t *testing.T) {
	got, err := RecordKey(nil, db.Key{"a": db.Value{Raw: "\xff", IsNull: true}})
	if err != nil {
		t.Fatalf("RecordKey: %v", err)
	}
	if got != `[["a",null]]` {
		t.Errorf("got %s", got)
	}
}

func TestRecordKeyDistinctRandomKeysGiveDistinctStrings(t *testing.T) {
	alphabet := []string{"", "a", "b", ",", "=", `"`, "[", "]", `\`, "null", "<", ">", "&", " ", "é", "𝄞", "\n", " "}
	random := rand.New(rand.NewSource(1))
	piece := func() string {
		out := ""
		for n := random.Intn(4); n > 0; n-- {
			out += alphabet[random.Intn(len(alphabet))]
		}
		return out
	}

	seen := map[string]db.Key{}
	for i := 0; i < 20000; i++ {
		key := db.Key{}
		for n := 1 + random.Intn(3); n > 0; n-- {
			if random.Intn(5) == 0 {
				key[piece()] = null
			} else {
				key[piece()] = text(piece())
			}
		}
		got, err := RecordKey(nil, key)
		if err != nil {
			t.Fatalf("RecordKey(%v): %v", key, err)
		}
		if previous, ok := seen[got]; ok && !reflect.DeepEqual(previous, key) {
			t.Fatalf("keys %v and %v both give %s", previous, key, got)
		}
		seen[got] = key
	}
}

func buildKey(nameA, valueA string, nullA bool, nameB, valueB string, nullB bool) db.Key {
	key := db.Key{}
	for _, field := range []struct {
		name, value string
		isNull      bool
	}{{nameA, valueA, nullA}, {nameB, valueB, nullB}} {
		if field.isNull {
			key[field.name] = null
		} else {
			key[field.name] = text(field.value)
		}
	}
	return key
}

func FuzzRecordKey(f *testing.F) {
	seeds := []string{",", "=", `"`, "[", "]", `\`, "<>&", "null", "", "𝄞", "\xff", "a,b=c", `["x","y"]`}
	for _, seed := range seeds {
		f.Add("a", seed, false, "b", seed, false)
		f.Add(seed, "v", false, "b", "w", true)
		f.Add("a", seed, true, "b", "", false)
	}

	f.Fuzz(func(t *testing.T, nameA, valueA string, nullA bool, nameB, valueB string, nullB bool) {
		key := buildKey(nameA, valueA, nullA, nameB, valueB, nullB)
		got, err := RecordKey(nil, key)
		if err != nil {
			if len(key) != 0 && !hasInvalidUTF8(key) {
				t.Fatalf("refused a valid non-empty key %v: %v", key, err)
			}
			return
		}
		if hasInvalidUTF8(key) {
			t.Fatalf("accepted a key with invalid UTF-8: %v -> %s", key, got)
		}

		var pairs [][2]*string
		if err := json.Unmarshal([]byte(got), &pairs); err != nil {
			t.Fatalf("output %q is not the expected JSON: %v", got, err)
		}
		decoded := db.Key{}
		for _, pair := range pairs {
			if pair[0] == nil {
				t.Fatalf("null field name in %q", got)
			}
			if pair[1] == nil {
				decoded[*pair[0]] = null
			} else {
				decoded[*pair[0]] = text(*pair[1])
			}
		}
		if !reflect.DeepEqual(decoded, key) {
			t.Fatalf("round trip lost information: %v -> %s -> %v", key, got, decoded)
		}
		if parsed, ok := ParseRecordKey(got); !ok || !reflect.DeepEqual(parsed, key) {
			t.Fatalf("ParseRecordKey(%s) = %v, %v, want %v", got, parsed, ok, key)
		}
	})
}

func hasInvalidUTF8(key db.Key) bool {
	for name, value := range key {
		if !utf8.ValidString(name) {
			return true
		}
		if !value.IsNull && !utf8.ValidString(value.Raw) {
			return true
		}
	}
	return false
}

func TestParseRecordKeyRefusesWhatRecordKeyDoesNotWrite(t *testing.T) {
	for _, text := range []string{``, `R`, `null`, `{}`, `[]`, `["k","v"]`, `[["k"]]`, `[["k","v","w"]]`, `[[null,"v"]]`, `[["k",1]]`, `[["k","a"],["k","b"]]`} {
		if key, ok := ParseRecordKey(text); ok || key != nil {
			t.Errorf("ParseRecordKey(%s) = %v, want none", text, key)
		}
	}
}

func TestResultRootIsTheArrayOfTheContract(t *testing.T) {
	for _, tt := range []struct {
		table, recordKey string
		id               int64
		want             string
	}{
		{"rnaseq_qc", `[["sample","S1"]]`, 42, `["rnaseq_qc",[["sample","S1"]],42]`},
		{`a "b" <&>`, `[["sample","S<1>&"],["x",null]]`, 0, `["a \"b\" <&>",[["sample","S<1>&"],["x",null]],0]`},
	} {
		if got, err := ResultRoot(tt.table, tt.recordKey, tt.id); got != tt.want || err != nil {
			t.Errorf("ResultRoot(%q, %q, %d) = %s, %v, want %s", tt.table, tt.recordKey, tt.id, got, err, tt.want)
		}
	}
}

func TestParseResultRootRefusesWhatResultRootDoesNotWrite(t *testing.T) {
	for _, root := range []string{``, `a`, `{}`, `["t"]`, `["t",[["k","v"]]]`, `["t",[["k","v"]],1,2]`, `["",[["k","v"]],1]`, `[1,[["k","v"]],1]`, `["t",[],1]`, `["t","k",1]`, `["t",[["k","v"]],"1"]`, `["t",[["k"]],1]`, `["t",[[null,"v"]],1]`} {
		_, _, _, err := ParseResultRoot(root)
		var domain *exitcode.Error
		if !errors.As(err, &domain) || domain.Code != "contract_mismatch" {
			t.Errorf("ParseResultRoot(%s) = %v, want contract_mismatch", root, err)
		}
	}
}

func FuzzParseResultRoot(f *testing.F) {
	f.Add(`["rnaseq_qc",[["sample","S1"]],42]`)
	f.Add(`["t",[["a","<\u2028>"],["b",null]],0]`)
	f.Fuzz(func(t *testing.T, root string) {
		table, recordKey, lastID, err := ParseResultRoot(root)
		if err != nil {
			var domain *exitcode.Error
			if !errors.As(err, &domain) {
				t.Fatalf("ParseResultRoot(%q): %v is not an exitcode.Error", root, err)
			}
			return
		}
		written, err := ResultRoot(table, recordKey, lastID)
		if err != nil {
			t.Fatal(err)
		}
		againTable, againKey, againID, err := ParseResultRoot(written)
		if err != nil || againTable != table || againID != lastID {
			t.Fatalf("%q came back as %q %q %d, %v", root, againTable, againKey, againID, err)
		}
		rewritten, err := ResultRoot(againTable, againKey, againID)
		if err != nil || rewritten != written {
			t.Fatalf("%q written again is %q, %v", written, rewritten, err)
		}
	})
}

func TestKeyNameHidesTheValuesAndKeepsTheRest(t *testing.T) {
	salt := make([]byte, 32)
	for i := range salt {
		salt[i] = byte(i)
	}
	restricted, public := db.NewStudy([]byte("restricted"), salt), db.NewStudy([]byte("public"), nil)
	tests := []struct {
		name      string
		study     db.Study
		recordKey string
		want      string
	}{
		{"the sample of the contract", restricted, `[["sample","SRR0000002"]]`, `[["sample","01d3012eabdaea74"]]`},
		{"a NULL stays NULL", restricted, `[["lane",null],["sample","SRR0000002"]]`, `[["lane",null],["sample","01d3012eabdaea74"]]`},
		{"an empty value is a value", restricted, `[["lane",""]]`, `[["lane","` + restricted.Name("") + `"]]`},
		{"not a key", restricted, "patient-7", "[REDACTED]"},
		{"a public study", public, `[["sample","SRR0000002"]]`, `[["sample","SRR0000002"]]`},
		{"not a key, in a public study", public, "patient-7", "patient-7"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := KeyName(tt.study, tt.recordKey); got != tt.want {
				t.Errorf("KeyName(%s) = %s, want %s", tt.recordKey, got, tt.want)
			}
		})
	}
}
