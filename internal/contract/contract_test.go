package contract

import (
	"fmt"
	"os"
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

func TestToolRunsDDLMatchesContractDocument(t *testing.T) {
	if !strings.Contains(document(t), ToolRunsDDL) {
		t.Error("ToolRunsDDL does not appear verbatim in docs/CONTRACT.md")
	}
}

func TestVersionMatchesContractDocument(t *testing.T) {
	if want := fmt.Sprintf("Contract version: **%d**.", Version); !strings.Contains(document(t), want) {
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
