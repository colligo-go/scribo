package provenance

import (
	"context"
	"slices"

	"github.com/colligo-go/scribo/internal/db"
	"github.com/colligo-go/scribo/internal/history"
)

type Record struct {
	Table string
	Key   string
}

type Finding struct {
	Fields []string
	Reason string
	Via    []Record
	File   db.InvalidFile
}

type Graph struct {
	edges       map[Record][]edge
	invalidated map[string][]db.InvalidFile
	broken      map[Record]edge
}

type edge struct {
	field   string
	root    string
	used    Record
	changed bool
}

func (e edge) isResult() bool {
	return e.used != Record{}
}

func LoadGraph(ctx context.Context, backend db.Backend) (*Graph, error) {
	files, err := backend.InvalidatedFiles(ctx)
	if err != nil {
		return nil, err
	}
	stored, err := backend.Edges(ctx)
	if err != nil {
		return nil, err
	}
	graph := &Graph{edges: map[Record][]edge{}, invalidated: map[string][]db.InvalidFile{}, broken: map[Record]edge{}}
	for _, file := range files {
		graph.invalidated[file.Root] = append(graph.invalidated[file.Root], file)
	}
	var order []Record
	columns := map[string][]db.Column{}
	changed := map[string]bool{}
	for _, input := range stored {
		record := Record{Table: input.Table, Key: input.RecordKey}
		next := edge{field: input.Field, root: input.Input.Root}
		if input.Input.Kind == db.InputResult {
			table, key, usedID, err := history.ParseResultRoot(next.root)
			if err != nil {
				return nil, err
			}
			next.used = Record{Table: table, Key: key}
			if _, read := columns[table]; !read {
				columns[table], err = backend.Columns(ctx, table)
				if err != nil {
					return nil, err
				}
			}
			if _, checked := changed[next.root]; !checked {
				changed[next.root], err = backend.ChangedSince(ctx, columns[table], table, key, usedID)
				if err != nil {
					return nil, err
				}
			}
			next.changed = changed[next.root]
		}
		if _, seen := graph.edges[record]; !seen {
			order = append(order, record)
		}
		graph.edges[record] = append(graph.edges[record], next)
	}
	graph.spread(order)
	return graph, nil
}

func (g *Graph) spread(order []Record) {
	type use struct {
		by   Record
		edge edge
	}
	users := map[Record][]use{}
	var queue []Record
	for _, record := range order {
		for _, edge := range g.edges[record] {
			if edge.isResult() {
				users[edge.used] = append(users[edge.used], use{by: record, edge: edge})
			}
			if _, known := g.broken[record]; !known && g.isInvalidated(edge) {
				g.broken[record] = edge
				queue = append(queue, record)
			}
		}
	}
	for ; len(queue) > 0; queue = queue[1:] {
		for _, use := range users[queue[0]] {
			if _, known := g.broken[use.by]; !known {
				g.broken[use.by] = use.edge
				queue = append(queue, use.by)
			}
		}
	}
}

func (g *Graph) isInvalidated(e edge) bool {
	return e.changed || (!e.isResult() && len(g.invalidated[e.root]) > 0)
}

func (g *Graph) HasInputs(record Record) bool {
	return len(g.edges[record]) > 0
}

func (g *Graph) IsStale(record Record) bool {
	_, stale := g.broken[record]
	return stale
}

func (g *Graph) StaleTables() []string {
	var tables []string
	for record := range g.broken {
		if !slices.Contains(tables, record.Table) {
			tables = append(tables, record.Table)
		}
	}
	slices.Sort(tables)
	return tables
}

func (g *Graph) Findings(record Record) []Finding {
	chosen := map[string]edge{}
	var fields []string
	for _, edge := range g.edges[record] {
		direct := g.isInvalidated(edge)
		best, seen := chosen[edge.field]
		if !direct && !g.IsStale(edge.used) {
			continue
		}
		if seen && (!direct || g.isInvalidated(best)) {
			continue
		}
		if !seen {
			fields = append(fields, edge.field)
		}
		chosen[edge.field] = edge
	}
	slices.Sort(fields)

	var findings []Finding
	position := map[string]int{}
	for _, field := range fields {
		root := chosen[field].root
		at, seen := position[root]
		if !seen {
			at = len(findings)
			position[root] = at
			findings = append(findings, g.trace(chosen[field]))
		}
		if field != "" {
			findings[at].Fields = append(findings[at].Fields, field)
		}
	}
	return findings
}

func (g *Graph) trace(e edge) Finding {
	var finding Finding
	for e.isResult() {
		finding.Via = append(finding.Via, e.used)
		if e.changed {
			finding.Reason = db.ReasonResultChanged
			return finding
		}
		e = g.broken[e.used]
	}
	finding.File = g.invalidated[e.root][0]
	finding.Reason = finding.File.Reason
	return finding
}

func (g *Graph) FilesOf(record Record, field string) []string {
	var roots []string
	seen := map[Record]bool{}
	pending := slices.DeleteFunc(slices.Clone(g.edges[record]), func(e edge) bool { return e.field != field && e.field != "" })
	for ; len(pending) > 0; pending = pending[1:] {
		next := pending[0]
		switch {
		case next.changed || seen[next.used]:
		case next.isResult():
			seen[next.used] = true
			pending = append(pending, g.edges[next.used]...)
		case !slices.Contains(roots, next.root):
			roots = append(roots, next.root)
		}
	}
	return roots
}

func (g *Graph) InvalidatedFile(root string) (db.InvalidFile, bool) {
	files := g.invalidated[root]
	if len(files) == 0 {
		return db.InvalidFile{}, false
	}
	return files[0], true
}

func (g *Graph) InvalidatedSamples(records []Record) []string {
	seen := map[Record]bool{}
	samples := map[string]bool{}
	pending := slices.Clone(records)
	for len(pending) > 0 {
		record := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		if seen[record] {
			continue
		}
		seen[record] = true
		for _, edge := range g.edges[record] {
			if edge.isResult() {
				pending = append(pending, edge.used)
				continue
			}
			for _, file := range g.invalidated[edge.root] {
				if file.Accession != "" {
					samples[file.Accession] = true
				}
			}
		}
	}
	names := make([]string, 0, len(samples))
	for name := range samples {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}
