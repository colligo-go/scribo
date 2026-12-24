package db

type Op int

const (
	OpEq Op = iota
	// OpNe keeps NULL too: it is the complement of OpEq.
	OpNe
	OpLt
	OpLe
	OpGt
	OpGe
	OpIsNull
	OpNotNull
)

func (o Op) String() string {
	switch o {
	case OpEq:
		return "="
	case OpNe:
		return "!="
	case OpLt:
		return "<"
	case OpLe:
		return "<="
	case OpGt:
		return ">"
	case OpGe:
		return ">="
	case OpIsNull:
		return "IS NULL"
	case OpNotNull:
		return "IS NOT NULL"
	}
	return "unknown"
}

func (o Op) Ordering() bool {
	return o == OpLt || o == OpLe || o == OpGt || o == OpGe
}

type Predicate struct {
	Field  string
	Op     Op
	Value  Value
	AsText bool
}

type Rows []Row
