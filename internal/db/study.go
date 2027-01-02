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

// TellsNamesApart is false in a restricted study without its salt, where every
// Name is the same.
func (s Study) TellsNamesApart() bool {
	return !s.Restricted || len(s.salt) == saltSize
}

// Name is what a message or a signal calls a sample or a file: the text itself,
// or in a restricted study its opaque id, as CONTRACT.md §3 defines it.
func (s Study) Name(text string) string {
	switch {
	case !s.Restricted:
		return text
	case !s.TellsNamesApart():
		return exitcode.Redacted
	}
	sum := blake3.Sum256(slices.Concat(s.salt, []byte(text)))
	return hex.EncodeToString(sum[:])[:opaqueDigits]
}
