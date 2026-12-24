package db

// Value is a real NULL only when IsNull is true, and then Raw is ignored.
// The text "null" is ordinary text.
type Value struct {
	Raw    string
	IsNull bool
}

func (v Value) Equal(other Value) bool {
	if v.IsNull || other.IsNull {
		return v.IsNull == other.IsNull
	}
	return v.Raw == other.Raw
}

type Key map[string]Value

type Values map[string]Value

type Row map[string]Value

type Column struct {
	Name         string
	DeclaredType string
	Affinity     string
	Nullable     bool
	Declared     bool
	// Collation is empty for a column in no unique key.
	Collation string
}
