package db

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"
)

func saltOfTheContract() []byte {
	salt := make([]byte, 32)
	for i := range salt {
		salt[i] = byte(i)
	}
	return salt
}

func TestTheNamesOfARestrictedStudyAreTheIdsOfTheContract(t *testing.T) {
	contract, err := os.ReadFile(filepath.Join("..", "..", "docs", "CONTRACT.md"))
	if err != nil {
		t.Fatal(err)
	}
	examples := regexp.MustCompile("`([^` ]+)` is `([0-9a-f]{16})`").FindAllSubmatch(contract, -1)
	if len(examples) != 2 {
		t.Fatalf("CONTRACT.md has %d examples of an opaque id, want the sample and the file of §3", len(examples))
	}
	study := NewStudy([]byte("restricted"), saltOfTheContract())
	if !study.TellsNamesApart() {
		t.Error("a restricted study with its salt does not tell its names apart")
	}
	for _, example := range examples {
		if got, want := study.Name(string(example[1])), string(example[2]); got != want {
			t.Errorf("Name(%q) = %q, want %q", example[1], got, want)
		}
	}
}

func TestANameNeedsTheWholeSalt(t *testing.T) {
	for _, salt := range [][]byte{nil, {}, saltOfTheContract()[:31], append(saltOfTheContract(), 32)} {
		study := NewStudy([]byte("restricted"), salt)
		if got := study.Name("SRR0000002"); got != "[REDACTED]" || study.TellsNamesApart() {
			t.Errorf("with a salt of %d bytes, Name = %q, apart from others %v, want [REDACTED] for all", len(salt), got, study.TellsNamesApart())
		}
	}
}

func TestANameIsHiddenOnlyInARestrictedStudy(t *testing.T) {
	for name, study := range map[string]Study{
		"a public study": NewStudy([]byte("public"), nil), "a public study with a salt": NewStudy([]byte("public"), saltOfTheContract()), "no study": {},
	} {
		if got := study.Name("SRR0000002"); got != "SRR0000002" || !study.TellsNamesApart() {
			t.Errorf("%s: Name = %q, apart from others %v, want the name itself", name, got, study.TellsNamesApart())
		}
	}
}

func TestOnlyAStudyThatSaysSoIsPublic(t *testing.T) {
	for classification, restricted := range map[string]bool{
		"public": false, "restricted": true, "": true, "Public": true, "public ": true, "open": true,
	} {
		study := NewStudy([]byte(classification), nil)
		if !study.Present || study.Restricted != restricted {
			t.Errorf("with the classification %q, NewStudy = %+v, want Restricted %v", classification, study, restricted)
		}
	}
	if none := (Study{}); none.Present || none.Restricted {
		t.Errorf("a database without a study is %+v", none)
	}
}
