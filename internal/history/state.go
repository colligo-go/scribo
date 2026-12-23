package history

import (
	"sort"

	"github.com/colligo-go/scribo/internal/db"
)

type Cutoff func(row db.HistoryRow) bool

func AtMoment(changedAt string) Cutoff {
	return func(row db.HistoryRow) bool { return row.ChangedAt <= changedAt }
}

func AtRow(id int64) Cutoff {
	return func(row db.HistoryRow) bool { return row.ID <= id }
}

func StateAt(rows []db.HistoryRow, cutoff Cutoff) (db.Row, []string) {
	state := db.Row{}
	firstAfter := map[string]string{}
	for _, row := range rows {
		if cutoff(row) {
			state[row.Field] = row.New
			continue
		}
		if _, seen := firstAfter[row.Field]; !seen {
			firstAfter[row.Field] = row.Source
		}
	}

	var approximate []string
	for field, source := range firstAfter {
		if source == "reconciled" {
			approximate = append(approximate, field)
		}
	}
	sort.Strings(approximate)
	return state, approximate
}
