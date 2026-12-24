package db

import (
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func document(t *testing.T) string {
	t.Helper()
	doc, err := os.ReadFile("../../docs/CONTRACT.md")
	if err != nil {
		t.Fatal(err)
	}
	return string(doc)
}

func TestTablesMatchContractDocument(t *testing.T) {
	doc := document(t)
	for _, table := range ContractTables {
		if !strings.HasPrefix(table.DDL, "CREATE TABLE IF NOT EXISTS "+table.Name+" (") {
			t.Errorf("the DDL of %s creates another table", table.Name)
		}
		if !strings.Contains(doc, "\n```sql\n"+table.DDL+"\n```\n") {
			t.Errorf("the DDL of %s is not, word for word, a block of docs/CONTRACT.md", table.Name)
		}
	}
	if blocks := strings.Count(doc, "\n```sql\n"); blocks != len(ContractTables) {
		t.Errorf("docs/CONTRACT.md defines %d tables, the code %d", blocks, len(ContractTables))
	}
}

func TestVersionMatchesContractDocument(t *testing.T) {
	if want := fmt.Sprintf("Contract version: **%d**.", ContractVersion); !strings.Contains(document(t), want) {
		t.Errorf("docs/CONTRACT.md does not say %q", want)
	}
}

func TestColligoTablesMatchContractDocument(t *testing.T) {
	_, names, _ := strings.Cut(document(t), "\n### Names\n")
	_, names, _ = strings.Cut(names, "\n```\n")
	names, _, found := strings.Cut(names, "\n```\n")
	if !found {
		t.Fatal("docs/CONTRACT.md §3 has no list of names")
	}
	if want := strings.Fields(names); !slices.Equal(ColligoTables, want) {
		t.Errorf("ColligoTables = %v\nthe document lists %v", ColligoTables, want)
	}
}

func TestColligoColumnsMatchContractDocument(t *testing.T) {
	for table, opening := range map[string]string{
		"samples": "Scribo reads: `",
		"files":   "Scribo reads, from `files`, `",
	} {
		_, list, found := strings.Cut(document(t), opening)
		if !found {
			t.Fatalf("docs/CONTRACT.md does not say what Scribo reads from %s", table)
		}
		list, _, _ = strings.Cut("`"+list, " and the facts")
		list, _, _ = strings.Cut(list, ". ")
		var names []string
		for _, name := range regexp.MustCompile("`([a-z0-9_]+)`").FindAllStringSubmatch(list, -1) {
			names = append(names, name[1])
		}
		if !slices.Equal(ColligoColumns[table], names) {
			t.Errorf("ColligoColumns[%q] = %v\nthe document lists %v", table, ColligoColumns[table], names)
		}
	}
}
