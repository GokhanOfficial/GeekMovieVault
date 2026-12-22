package handler

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jmoiron/sqlx"
	sqlite3 "github.com/mattn/go-sqlite3"

	"geekmovievault/internal/config"
	"geekmovievault/internal/database"
	"geekmovievault/internal/kratos"
	"geekmovievault/internal/middleware"
)

// dbSpy counts the statements a package issues, and can hold a chosen statement
// open while it does.
//
// Why a driver wrapper rather than a counter in the handler: an assertion about
// "how many database reads did this stampede cause" is only meaningful if the
// measurement is at the database. A counter next to the call site would prove
// that the counter is what the author believed it to be.
//
// database/sql offers no hook between a query and the driver, so the wrapper sits
// at the lowest level that is still observable: driver.Conn.
type dbSpy struct {
	mu sync.Mutex
	// stmts records every statement, in order, for the assertions that care
	// about a specific query ("FROM genres").
	stmts []string
	// transactions counts BeginTx/Commit/Rollback so a batch can be proven to be
	// one transaction rather than N.
	transactions int
	commits      int
	rollbacks    int

	// hold is called with the statement before it runs. Returning an error
	// aborts it, which is how a test drives a "database is wedged" scenario.
	hold func(ctx context.Context, stmt string) error
}

// note records one statement occurrence.
func (s *dbSpy) note(stmt string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stmts = append(s.stmts, stmt)
	if stmt == "BEGIN" {
		s.transactions++
	}
}

// reset forgets everything recorded so far.
//
// The migrations run four transactions of their own, so a test that wants to
// measure *its* database traffic has to start from a clean slate.
func (s *dbSpy) reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stmts = nil
	s.transactions = 0
	s.commits = 0
	s.rollbacks = 0
}

// count returns how many recorded statements contain substr.
func (s *dbSpy) count(substr string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, stmt := range s.stmts {
		if strings.Contains(stmt, substr) {
			n++
		}
	}
	return n
}

// counts returns the transaction counters.
func (s *dbSpy) counts() (begins, commits, rollbacks int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.transactions, s.commits, s.rollbacks
}

// holdCtx runs the hold hook if one is installed.
func (s *dbSpy) holdCtx(ctx context.Context, stmt string) error {
	s.mu.Lock()
	hold := s.hold
	s.mu.Unlock()
	if hold == nil {
		return nil
	}
	return hold(ctx, stmt)
}

// setHold installs (or clears) the hold hook. A test uses it to arm the hook only
// for the phase it cares about — holding the very first query would be caught by
// the handler's own load timeout instead of the behaviour under test.
func (s *dbSpy) setHold(hold func(ctx context.Context, stmt string) error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.hold = hold
}

// --- driver plumbing ---

// spyDriverName is registered once; the concrete spy is looked up per DSN so
// several tests can spy on different databases at the same time.
const spyDriverName = "gmv-sqlite3-spy"

var spyRegistry sync.Map // dsn -> *dbSpy

var registerSpyDriver sync.Once

func init() {
	registerSpyDriver.Do(func() {
		sql.Register(spyDriverName, &spyDriver{base: &sqlite3.SQLiteDriver{}})
	})
}

type spyDriver struct{ base driver.Driver }

func (d *spyDriver) Open(dsn string) (driver.Conn, error) {
	inner, err := d.base.Open(dsn)
	if err != nil {
		return nil, err
	}
	spy, _ := spyRegistry.Load(dsn)
	sc := &spyConn{inner: inner}
	if spy != nil {
		sc.spy = spy.(*dbSpy)
	}
	return sc, nil
}

type spyConn struct {
	inner driver.Conn
	spy   *dbSpy
}

// record shortens the "no spy installed" case to a no-op.
func (c *spyConn) record(stmt string) {
	if c.spy != nil {
		c.spy.note(stmt)
	}
}

func (c *spyConn) Prepare(query string) (driver.Stmt, error) { return c.inner.Prepare(query) }
func (c *spyConn) Close() error                              { return c.inner.Close() }

// Begin is required by driver.Conn but deprecated in favour of ConnBeginTx,
// which is what database/sql actually calls. Delegating keeps the statement
// counter honest whichever entry point is taken.
func (c *spyConn) Begin() (driver.Tx, error) {
	return c.BeginTx(context.Background(), driver.TxOptions{})
}

func (c *spyConn) BeginTx(ctx context.Context, opts driver.TxOptions) (driver.Tx, error) {
	c.record("BEGIN")
	bt, ok := c.inner.(driver.ConnBeginTx)
	if !ok {
		// Every driver this wraps is go-sqlite3, which implements ConnBeginTx.
		// Falling back to the deprecated Conn.Begin would only hide a driver
		// swap behind a test that silently stopped measuring anything.
		return nil, errors.New("dbspy: wrapped driver does not implement driver.ConnBeginTx")
	}
	tx, err := bt.BeginTx(ctx, opts)
	if err != nil {
		return nil, err
	}
	if c.spy == nil {
		return tx, nil
	}
	return &spyTx{inner: tx, spy: c.spy}, nil
}

func (c *spyConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	c.record(query)
	if c.spy != nil {
		if err := c.spy.holdCtx(ctx, query); err != nil {
			return nil, err
		}
	}
	qc, ok := c.inner.(driver.QueryerContext)
	if !ok {
		return nil, driver.ErrSkip
	}
	return qc.QueryContext(ctx, query, args)
}

func (c *spyConn) ExecContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	c.record(query)
	if c.spy != nil {
		if err := c.spy.holdCtx(ctx, query); err != nil {
			return nil, err
		}
	}
	ec, ok := c.inner.(driver.ExecerContext)
	if !ok {
		return nil, driver.ErrSkip
	}
	return ec.ExecContext(ctx, query, args)
}

// The optional interfaces below are delegated so connection pooling and health
// checks behave exactly as they do for the real driver. Losing ResetSession
// would silently change how often connections are recycled and make a test
// measure something other than what production does.
func (c *spyConn) Ping(ctx context.Context) error {
	if p, ok := c.inner.(driver.Pinger); ok {
		return p.Ping(ctx)
	}
	return nil
}

func (c *spyConn) ResetSession(ctx context.Context) error {
	if r, ok := c.inner.(driver.SessionResetter); ok {
		return r.ResetSession(ctx)
	}
	return nil
}

func (c *spyConn) IsValid() bool {
	if v, ok := c.inner.(driver.Validator); ok {
		return v.IsValid()
	}
	return true
}

type spyTx struct {
	inner driver.Tx
	spy   *dbSpy
}

func (t *spyTx) Commit() error {
	t.spy.mu.Lock()
	t.spy.commits++
	t.spy.mu.Unlock()
	return t.inner.Commit()
}

func (t *spyTx) Rollback() error {
	t.spy.mu.Lock()
	t.spy.rollbacks++
	t.spy.mu.Unlock()
	return t.inner.Rollback()
}

// newSpyDB opens a migrated, file-backed database behind the spy driver and
// returns it with the spy.
//
// A file, never ":memory:", for the same reason newTestDB uses one: the pool has
// several connections and every connection to an in-memory database gets its own
// empty copy.
func newSpyDB(t *testing.T, hold func(ctx context.Context, stmt string) error) (*sqlx.DB, *dbSpy) {
	t.Helper()

	dir, err := os.MkdirTemp("", "gmv-spy-test-")
	if err != nil {
		t.Fatalf("temp dir: %v", err)
	}
	dsn := "file:" + filepath.Join(dir, "spy.db") +
		"?_journal_mode=WAL&_busy_timeout=5000&_foreign_keys=ON"

	spy := &dbSpy{hold: hold}
	spyRegistry.Store(dsn, spy)
	t.Cleanup(func() { spyRegistry.Delete(dsn) })

	db, err := sqlx.Open(spyDriverName, dsn)
	if err != nil {
		_ = os.RemoveAll(dir)
		t.Fatalf("open spy db: %v", err)
	}
	db.SetMaxOpenConns(6)
	db.SetMaxIdleConns(6)
	if err := database.Migrate(db); err != nil {
		_ = db.Close()
		_ = os.RemoveAll(dir)
		t.Fatalf("migrate: %v", err)
	}
	t.Cleanup(func() {
		_ = db.Close()
		for i := 0; i < 50; i++ {
			if err := os.RemoveAll(dir); err == nil {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Logf("could not remove the temp database directory %s", dir)
	})
	return db, spy
}

// newSpyHandler builds a Handler on a spied database, mirroring newTestHandler so
// the only difference a test can observe is the instrumentation.
func newSpyHandler(t *testing.T, hold func(ctx context.Context, stmt string) error) (*Handler, *dbSpy) {
	t.Helper()
	db, spy := newSpyDB(t, hold)
	cfg := &config.Config{
		JWTSecret: "handler-test-secret-value-long-enough-0123456789",
	}
	h := &Handler{
		DB:        db,
		Config:    cfg,
		Catalog:   newFakeCatalog(),
		Providers: newFakeSources(),
		Auth:      middleware.NewAuthMiddleware(db, kratos.NewClient("http://kratos.invalid"), cfg),
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = h.Close(ctx)
	})
	return h, spy
}

// spyErr is what a hold hook returns to make a statement fail.
var spyErr = fmt.Errorf("dbSpy: statement held")
