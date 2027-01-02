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

func TestOpaqueIsTheIdOfTheContract(t *testing.T) {
	contract, err := os.ReadFile(filepath.Join("..", "..", "docs", "CONTRACT.md"))
	if err != nil {
		t.Fatal(err)
	}
	examples := regexp.MustCompile("`([^` ]+)` is `([0-9a-f]{16})`").FindAllSubmatch(contract, -1)
	if len(examples) != 2 {
		t.Fatalf("CONTRACT.md has %d examples of an opaque id, want the sample and the file of §3", len(examples))
	}
	study := NewStudy([]byte("restricted"), saltOfTheContract())
	for _, example := range examples {
		if got, want := study.Opaque(string(example[1])), string(example[2]); got != want {
			t.Errorf("Opaque(%q) = %q, want %q", example[1], got, want)
		}
	}
}

func TestOpaqueNeedsTheWholeSalt(t *testing.T) {
	for _, salt := range [][]byte{nil, {}, saltOfTheContract()[:31], append(saltOfTheContract(), 32)} {
		if got := NewStudy([]byte("restricted"), salt).Opaque("SRR0000002"); got != "[REDACTED]" {
			t.Errorf("with a salt of %d bytes, Opaque = %q, want [REDACTED]", len(salt), got)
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
