package validate

import (
	"errors"
	"testing"

	"github.com/colligo-go/scribo/internal/db"
	"github.com/colligo-go/scribo/internal/exitcode"
)

func TestTolerance(t *testing.T) {
	for _, tt := range []struct {
		text, old, new string
		within         bool
	}{
		{"rate=0.01", "94.3", "94.31", true},
		{"rate=0.01", "94.31", "94.3", true},
		{"rate=0.01", "94.3", "94.311", false},
		{"rate=.1", "0.3", "0.1", false},
		{"rate=0.2", "0.3", "0.1", true},
		{"rate=0", "1", "1.0000001", false},
		{"rate=1e-3", "0", "0.001", true},
		{"rate=1%", "200", "202", true},
		{"rate=1%", "200", "198", true},
		{"rate=1%", "200", "202.1", false},
		{"rate=1%", "-200", "-202", true},
		{"rate=1%", "0", "0.0001", false},
		{"rate=100%", "-5", "0", true},
		{"rate=1", "9007199254740993", "9007199254740995", false},
		{"rate=2", "9007199254740993", "9007199254740995", true},
	} {
		field, tolerance, err := ParseTolerance(tt.text)
		if err != nil || field != "rate" {
			t.Errorf("%s: field %q, error %v", tt.text, field, err)
			continue
		}
		before, _ := db.Number(db.Value{Raw: tt.old})
		after, _ := db.Number(db.Value{Raw: tt.new})
		if got := tolerance.Within(before, after); got != tt.within {
			t.Errorf("%s: %s and %s within = %v, want %v", tt.text, tt.old, tt.new, got, tt.within)
		}
	}
}

func TestParseToleranceRefusals(t *testing.T) {
	for _, text := range []string{"", "rate", "=1", "rate=", "rate=%", "rate=-1", "rate=-1%", "rate=x", "rate=1/3", "rate=0x1", "rate=1e999", "rate=1 %", "rate=NaN", "rate=Inf"} {
		_, _, err := ParseTolerance(text)
		var domain *exitcode.Error
		if !errors.As(err, &domain) || domain.Status != exitcode.Usage {
			t.Errorf("%q: error %v, want a usage error", text, err)
		}
	}
}

func TestANegativeZeroIsATolerance(t *testing.T) {
	_, tolerance, err := ParseTolerance("rate=-0")
	if err != nil {
		t.Fatal(err)
	}
	one, _ := db.Number(db.Value{Raw: "1"})
	if !tolerance.Within(one, one) {
		t.Error("equal values are not within a tolerance of zero")
	}
}
