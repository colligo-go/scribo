package db

import (
	"encoding/hex"
	"slices"

	"github.com/colligo-go/scribo/internal/exitcode"
	"lukechampine.com/blake3"
)

const (
	saltSize     = 32
	opaqueDigits = 16
)

// Study is what the database says of the Colligo study it holds. The zero
// value is a database with none.
type Study struct {
	Present bool

	// Restricted is false only when the study says that it is public.
	Restricted bool

	salt []byte
}

// NewStudy takes the two values of study_meta that Scribo reads, nil for one
// that is not there.
func NewStudy(classification, salt []byte) Study {
	return Study{Present: true, Restricted: string(classification) != "public", salt: salt}
}

// Opaque is the id by which both tools name a sample or a file of a restricted
// study, as CONTRACT.md §3 defines it.
func (s Study) Opaque(text string) string {
	if len(s.salt) != saltSize {
		return exitcode.Redacted
	}
	sum := blake3.Sum256(slices.Concat(s.salt, []byte(text)))
	return hex.EncodeToString(sum[:])[:opaqueDigits]
}
