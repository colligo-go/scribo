package validate

import (
	"fmt"
	"math/big"
	"strings"

	"github.com/colligo-go/scribo/internal/db"
	"github.com/colligo-go/scribo/internal/exitcode"
)

type Tolerance struct {
	limit    *big.Rat
	relative bool
}

func ParseTolerance(text string) (string, Tolerance, error) {
	field, amount, _ := strings.Cut(text, "=")
	number, relative := strings.CutSuffix(amount, "%")
	limit, ok := db.Number(db.Value{Raw: number})
	if field == "" || !ok || limit.Sign() < 0 {
		return "", Tolerance{}, exitcode.New(exitcode.Usage, exitcode.CodeUsage,
			fmt.Sprintf("--tolerance %q must be FIELD=NUMBER or FIELD=NUMBER%%, and the number cannot be negative", text),
			"for example --tolerance Alignment_Rate=0.01, or --tolerance Mapped_Reads=1% for a part of the first value")
	}
	return field, Tolerance{limit: limit, relative: relative}, nil
}

func (t Tolerance) Within(before, after *big.Rat) bool {
	difference := new(big.Rat).Sub(after, before)
	limit := t.limit
	if t.relative {
		difference.Mul(difference, big.NewRat(100, 1))
		limit = new(big.Rat).Mul(limit, new(big.Rat).Abs(before))
	}
	return difference.Abs(difference).Cmp(limit) <= 0
}
