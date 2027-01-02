package sqlite

import (
	"context"
	"database/sql/driver"
	"time"
)

// tracer opens connections that tell of each statement they run, as it was
// written, and of the time SQLite took. It says nothing while tell is nil.
type tracer struct {
	driver.Connector
	tell func(statement string, took time.Duration)
}

// sqliteConn is every interface that database/sql looks for in a connection of
// the driver: one that the wrapper hid would change how the database is used.
type sqliteConn interface {
	driver.Conn
	driver.ConnBeginTx
	driver.ConnPrepareContext
	driver.ExecerContext
	driver.QueryerContext
	driver.Pinger
	driver.SessionResetter
	driver.Validator
}

type sqliteStmt interface {
	driver.Stmt
	driver.StmtExecContext
	driver.StmtQueryContext
}

type tracedConn struct {
	sqliteConn
	trace *tracer
}

type tracedStmt struct {
	sqliteStmt
	trace     *tracer
	statement string
}

type tracedTx struct {
	driver.Tx
	trace *tracer
}

type tracedRows struct {
	driver.Rows
	trace     *tracer
	statement string
	took      time.Duration
}

func (t *tracer) Connect(ctx context.Context) (driver.Conn, error) {
	conn, err := t.Connector.Connect(ctx)
	if err != nil {
		return nil, err
	}
	return tracedConn{conn.(sqliteConn), t}, nil
}

func (t *tracer) ran(statement string, start time.Time) {
	t.took(statement, time.Since(start))
}

func (t *tracer) took(statement string, took time.Duration) {
	if t.tell != nil {
		t.tell(statement, took)
	}
}

func (c tracedConn) BeginTx(ctx context.Context, opts driver.TxOptions) (driver.Tx, error) {
	defer c.trace.ran("BEGIN", time.Now())
	tx, err := c.sqliteConn.BeginTx(ctx, opts)
	if err != nil {
		return nil, err
	}
	return tracedTx{tx, c.trace}, nil
}

func (c tracedConn) PrepareContext(ctx context.Context, statement string) (driver.Stmt, error) {
	stmt, err := c.sqliteConn.PrepareContext(ctx, statement)
	if err != nil {
		return nil, err
	}
	return tracedStmt{stmt.(sqliteStmt), c.trace, statement}, nil
}

func (c tracedConn) ExecContext(ctx context.Context, statement string, args []driver.NamedValue) (driver.Result, error) {
	defer c.trace.ran(statement, time.Now())
	return c.sqliteConn.ExecContext(ctx, statement, args)
}

func (c tracedConn) QueryContext(ctx context.Context, statement string, args []driver.NamedValue) (driver.Rows, error) {
	start := time.Now()
	rows, err := c.sqliteConn.QueryContext(ctx, statement, args)
	if err != nil {
		c.trace.ran(statement, start)
		return nil, err
	}
	return &tracedRows{rows, c.trace, statement, time.Since(start)}, nil
}

func (s tracedStmt) ExecContext(ctx context.Context, args []driver.NamedValue) (driver.Result, error) {
	defer s.trace.ran(s.statement, time.Now())
	return s.sqliteStmt.ExecContext(ctx, args)
}

func (t tracedTx) Commit() error {
	defer t.trace.ran("COMMIT", time.Now())
	return t.Tx.Commit()
}

func (t tracedTx) Rollback() error {
	defer t.trace.ran("ROLLBACK", time.Now())
	return t.Tx.Rollback()
}

// Next counts only the time of SQLite, which finds a row when it is asked for,
// and not that of what is done with it.
func (r *tracedRows) Next(row []driver.Value) error {
	start := time.Now()
	err := r.Rows.Next(row)
	r.took += time.Since(start)
	return err
}

func (r *tracedRows) Close() error {
	start := time.Now()
	err := r.Rows.Close()
	r.trace.took(r.statement, r.took+time.Since(start))
	return err
}
