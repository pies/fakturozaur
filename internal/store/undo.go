package store

import (
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"sync"
)

// Changes are recorded by triggers: the first time that a step touches a row, its old
// version is copied. To undo a step is to put the old versions back. The steps live as long
// as the program does.

var tables = []string{"companies", "clients", "products", "templates", "invoices"}

const maxSteps = 50

type step struct {
	label string
	rows  []row
	after []func() error // what is not in the database
	open  bool           // the next edit of the same row belongs to it
}

type row struct {
	table string
	id    int64
	old   []any    // nil for a new row
	now   [32]byte // the sum of the version that the step left
}

type history struct {
	recording sync.Mutex
	mu        sync.Mutex
	steps     []*step
	current   *step
}

// ErrChanged is for a step that can't be undone any more.
var ErrChanged = errors.New("tej zmiany nie da się już cofnąć, bo te dane zmieniły się później")

func (s *Store) watch() error {
	q := "CREATE TEMP TABLE recording (active INTEGER); INSERT INTO recording VALUES (0);" +
		"CREATE TEMP TABLE touched (tbl TEXT, id INTEGER, PRIMARY KEY (tbl, id));"
	for _, t := range tables {
		q += fmt.Sprintf(`CREATE TEMP TABLE old_%[1]s AS SELECT * FROM main.%[1]s WHERE 0;
CREATE TEMP TRIGGER new_%[1]s AFTER INSERT ON main.%[1]s WHEN (SELECT active FROM recording) BEGIN
	INSERT OR IGNORE INTO touched VALUES ('%[1]s', NEW.id); END;`, t)
		for _, event := range []string{"UPDATE", "DELETE"} {
			q += fmt.Sprintf(`CREATE TEMP TRIGGER %[2]s_%[1]s BEFORE %[2]s ON main.%[1]s WHEN (SELECT active FROM recording) BEGIN
	INSERT INTO old_%[1]s SELECT * FROM %[1]s WHERE id=OLD.id AND NOT EXISTS (SELECT 1 FROM touched WHERE tbl='%[1]s' AND id=OLD.id);
	INSERT OR IGNORE INTO touched VALUES ('%[1]s', OLD.id); END;`, t, event)
		}
	}
	_, err := s.db.Exec(q)
	return err
}

// Record does something that can be undone as one step, also when it only got half way.
func (s *Store) Record(label string, f func() error) error { return s.record(label, false, f) }

// RecordEdit is Record for saving while somebody types: until Seal, the changes of one row
// are one step.
func (s *Store) RecordEdit(label string, f func() error) error { return s.record(label, true, f) }

// Seal ends the step of RecordEdit.
func (s *Store) Seal() {
	s.history.mu.Lock()
	defer s.history.mu.Unlock()
	for _, x := range s.history.steps {
		x.open = false
	}
}

func (s *Store) record(label string, edit bool, f func() error) error {
	h := &s.history
	if !h.recording.TryLock() { // part of another step
		return f()
	}
	defer h.recording.Unlock()
	if _, err := s.db.Exec("UPDATE recording SET active=1"); err != nil {
		return err
	}
	x := &step{label: label, open: edit}
	h.mu.Lock()
	h.current = x
	h.mu.Unlock()
	failed := f()
	h.mu.Lock()
	defer h.mu.Unlock()
	h.current = nil
	if err := s.collect(x); err != nil {
		return errors.Join(failed, fmt.Errorf("nie da się zapamiętać zmiany do cofnięcia: %w", err))
	}
	if len(x.rows) == 0 && len(x.after) == 0 {
		return failed
	}
	if n := len(h.steps); edit && n > 0 && len(x.rows) == 1 {
		if last := h.steps[n-1]; last.open && len(last.rows) == 1 && last.rows[0].table == x.rows[0].table && last.rows[0].id == x.rows[0].id {
			last.rows[0].now, last.label = x.rows[0].now, label
			if sum(last.rows[0].old) == last.rows[0].now { // back where it was
				h.steps = h.steps[:n-1]
			}
			return failed
		}
	}
	h.steps = append(h.steps, x)
	if len(h.steps) > maxSteps {
		h.steps = slices.Delete(h.steps, 0, 1)
	}
	return failed
}

// collect reads what the triggers wrote.
func (s *Store) collect(x *step) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	rows, err := tx.Query("SELECT tbl, id FROM touched")
	if err != nil {
		return err
	}
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.table, &r.id); err != nil {
			rows.Close()
			return err
		}
		x.rows = append(x.rows, r)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for i := range x.rows {
		r := &x.rows[i]
		if r.old, err = values(tx, "old_"+r.table, r.id); err != nil {
			return err
		}
		now, err := values(tx, r.table, r.id)
		if err != nil {
			return err
		}
		r.now = sum(now)
	}
	// A row that came and went again leaves nothing to undo.
	x.rows = slices.DeleteFunc(x.rows, func(r row) bool { return sum(r.old) == r.now })
	q := "UPDATE recording SET active=0; DELETE FROM touched;"
	for _, t := range tables {
		q += "DELETE FROM old_" + t + ";"
	}
	if _, err := tx.Exec(q); err != nil {
		return err
	}
	return tx.Commit()
}

func values(tx *sql.Tx, table string, id int64) ([]any, error) {
	rows, err := tx.Query("SELECT * FROM "+table+" WHERE id=?", id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	if !rows.Next() {
		return nil, rows.Err()
	}
	columns, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	out, to := make([]any, len(columns)), make([]any, len(columns))
	for i := range out {
		to[i] = &out[i]
	}
	return out, rows.Scan(to...)
}

func sum(values []any) [32]byte {
	h := sha256.New()
	for _, v := range values {
		if b, ok := v.([]byte); ok {
			fmt.Fprintf(h, "blob %d ", len(b))
			h.Write(b)
			continue
		}
		fmt.Fprintf(h, "%T %q ", v, fmt.Sprint(v))
	}
	return [32]byte(h.Sum(nil))
}

// OnUndo adds something to the step that is being recorded, to do when it is undone.
func (s *Store) OnUndo(f func() error) {
	s.history.mu.Lock()
	defer s.history.mu.Unlock()
	if s.history.current != nil {
		s.history.current.after = append(s.history.current.after, f)
	}
}

// Last is the label of the step that Undo would undo, or "".
func (s *Store) Last() string {
	s.history.mu.Lock()
	defer s.history.mu.Unlock()
	if n := len(s.history.steps); n > 0 {
		return s.history.steps[n-1].label
	}
	return ""
}

// ForgetInvoice drops the steps of an invoice that was sent: there is no way back.
func (s *Store) ForgetInvoice(id int64) {
	s.history.mu.Lock()
	defer s.history.mu.Unlock()
	s.history.steps = slices.DeleteFunc(s.history.steps, func(x *step) bool {
		return slices.ContainsFunc(x.rows, func(r row) bool { return r.table == "invoices" && r.id == id })
	})
}

// Undo undoes the last step, all of it or nothing. A step that can't be undone is dropped.
func (s *Store) Undo() (string, error) {
	h := &s.history
	h.mu.Lock()
	defer h.mu.Unlock()
	n := len(h.steps)
	if n == 0 {
		return "", errors.New("nie ma czego cofnąć")
	}
	x := h.steps[n-1]
	if err := s.restore(x); err != nil {
		if errors.Is(err, ErrChanged) {
			h.steps = h.steps[:n-1]
		}
		return x.label, err
	}
	h.steps = h.steps[:n-1]
	var errs []error
	for _, f := range slices.Backward(x.after) {
		errs = append(errs, f())
	}
	return x.label, errors.Join(errs...)
}

func (s *Store) restore(x *step) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec("PRAGMA defer_foreign_keys=1"); err != nil {
		return err
	}
	for _, r := range x.rows {
		now, err := values(tx, r.table, r.id)
		if err != nil {
			return err
		}
		if sum(now) != r.now {
			return ErrChanged
		}
		if r.table == "invoices" && now != nil {
			// An invoice that was sent stays one: its old version has to be just as far.
			status := fmt.Sprint(now[2])
			if (status == "sending" || status == "accepted") && (r.old == nil || fmt.Sprint(r.old[2]) != status) {
				return ErrChanged
			}
		}
		if _, err := tx.Exec("DELETE FROM "+r.table+" WHERE id=?", r.id); err != nil {
			return err
		}
	}
	for _, r := range x.rows {
		if r.old == nil {
			continue
		}
		marks := "?"
		for range r.old[1:] {
			marks += ",?"
		}
		if _, err := tx.Exec("INSERT INTO "+r.table+" VALUES ("+marks+")", r.old...); err != nil {
			return err
		}
	}
	// Something newer may belong to a company that would go away.
	var orphans int
	if err := tx.QueryRow(`SELECT (SELECT COUNT(*) FROM invoices WHERE company_id NOT IN (SELECT id FROM companies)) +
		(SELECT COUNT(*) FROM templates WHERE company_id NOT IN (SELECT id FROM companies))`).Scan(&orphans); err != nil {
		return err
	}
	if orphans > 0 {
		return ErrChanged
	}
	return tx.Commit()
}
