package validate

import (
	"errors"
	"strings"
	"testing"

	"github.com/colligo-go/scribo/internal/db"
	"github.com/colligo-go/scribo/internal/exitcode"
)

func FuzzParseTolerance(f *testing.F) {
	for _, seed := range []string{"rate=0.01", "rate=1%", "a=b=1", "=1", "rate", "", "rate=1e-999999999", "rate=1e999999999", "rate=1/3", "é=+.5%", "rate=%"} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, text string) {
		field, tolerance, err := ParseTolerance(text)
		if err != nil {
			var domain *exitcode.Error
			if !errors.As(err, &domain) {
				t.Fatalf("%q: error %v is not an *exitcode.Error", text, err)
			}
			return
		}
		if field == "" || !strings.HasPrefix(text, field+"=") {
			t.Fatalf("%q: field %q", text, field)
		}
		for _, value := range []string{"0", "-3", "94.3", "1e300"} {
			number, _ := db.Number(db.Value{Raw: value})
			if !tolerance.Within(number, number) {
				t.Fatalf("%q: %s is not within a tolerance of itself", text, value)
			}
		}
	})
}
