package sqlite

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/colligo-go/scribo/internal/db"
	"github.com/colligo-go/scribo/internal/exitcode"
)

func timestamp(at time.Time) string {
	return at.UTC().Format("2006-01-02T15:04:05.000Z")
}

var now = func() string {
	return timestamp(time.Now())
}

func nullable(text string) sql.NullString {
	return sql.NullString{String: text, Valid: text != ""}
}

func (b *Backend) BeginRun(ctx context.Context, meta db.RunMeta) (int64, error) {
	if err := b.guard(); err != nil {
		return 0, err
	}
	shape, err := encodeShape(meta.ArgvShape)
	if err != nil {
		return 0, translate(err)
	}
	var runID int64
	err = b.inTx(ctx, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx,
			`INSERT INTO tool_runs
				(contract_version, tool, tool_version, git_sha, go_version, host, step, config_hash, argv_shape, started_at)
			VALUES (?, 'scribo', ?, ?, ?, ?, ?, ?, ?, ?)`,
			db.ContractVersion, meta.ToolVersion, meta.GitSHA, meta.GoVersion,
			nullable(meta.Host), nullable(meta.Step), nullable(meta.ConfigHash),
			shape, now())
		if err != nil {
			return err
		}
		runID, err = result.LastInsertId()
		return err
	})
	return runID, translate(err)
}

func encodeShape(shape db.CommandShape) (string, error) {
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	err := encoder.Encode(shape)
	return strings.TrimSuffix(buffer.String(), "\n"), err
}

func declaredIn(argvShape string) []string {
	var shape db.CommandShape
	if json.Unmarshal([]byte(argvShape), &shape) != nil {
		return nil
	}
	return shape.Declares
}

func (b *Backend) EndRun(ctx context.Context, runID int64, exitCode int) error {
	if err := b.guard(); err != nil {
		return err
	}
	return translate(b.inTx(ctx, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx,
			`UPDATE tool_runs SET ended_at = ?, exit_code = ?
			WHERE id = ? AND tool = 'scribo' AND ended_at IS NULL`,
			now(), exitCode, runID)
		if err != nil {
			return err
		}
		affected, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if affected != 1 {
			return exitcode.New(exitcode.System, exitcode.CodeInternal,
				fmt.Sprintf("run %d is not an open Scribo run", runID), "")
		}
		return nil
	}))
}
