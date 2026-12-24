package db

type ColumnDefinition struct {
	Name    string
	Type    string
	NotNull bool
}

type TableDefinition struct {
	Name    string
	Columns []ColumnDefinition
	Unique  []string
}
