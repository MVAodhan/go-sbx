package store

import (
	"database/sql"
	"fmt"
	"time"
)

// Operation is one lifecycle attempt against a sandbox (create, start, stop,
// remove, exec, prune). Status is running | succeeded | failed.
type Operation struct {
	ID          int64  `json:"id"`
	SandboxName string `json:"sandboxName"`
	Op          string `json:"op"`
	Status      string `json:"status"`
	Detail      string `json:"detail"`
	StartedAt   string `json:"startedAt"`
	FinishedAt  string `json:"finishedAt"`
}

func nowRFC3339() string { return time.Now().UTC().Format(time.RFC3339) }

// StartOperation records a running operation and returns its id.
func (s *Store) StartOperation(sandboxName, op string) (int64, error) {
	res, err := s.db.Exec(
		`INSERT INTO operations (sandbox_name, op, status, started_at) VALUES (?, ?, 'running', ?)`,
		sandboxName, op, nowRFC3339(),
	)
	if err != nil {
		return 0, fmt.Errorf("start operation %s/%s: %w", sandboxName, op, err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("operation insert id: %w", err)
	}
	return id, nil
}

// FinishOperation marks an operation succeeded or failed with an optional detail.
func (s *Store) FinishOperation(id int64, status, detail string) error {
	if _, err := s.db.Exec(
		`UPDATE operations SET status = ?, detail = ?, finished_at = ? WHERE id = ?`,
		status, detail, nowRFC3339(), id,
	); err != nil {
		return fmt.Errorf("finish operation %d: %w", id, err)
	}
	return nil
}

const operationColumns = `id, sandbox_name, op, status, COALESCE(detail, ''), started_at, COALESCE(finished_at, '')`

func scanOperation(rows *sql.Rows) (Operation, error) {
	var o Operation
	err := rows.Scan(&o.ID, &o.SandboxName, &o.Op, &o.Status, &o.Detail, &o.StartedAt, &o.FinishedAt)
	return o, err
}

// Operation fetches one operation row. Returns sql.ErrNoRows when unknown.
func (s *Store) Operation(id int64) (Operation, error) {
	rows, err := s.db.Query(`SELECT `+operationColumns+` FROM operations WHERE id = ?`, id)
	if err != nil {
		return Operation{}, fmt.Errorf("get operation %d: %w", id, err)
	}
	defer rows.Close()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return Operation{}, err
		}
		return Operation{}, sql.ErrNoRows
	}
	return scanOperation(rows)
}

// RecentOperations returns the newest operations, most recent first.
func (s *Store) RecentOperations(limit int) ([]Operation, error) {
	rows, err := s.db.Query(
		`SELECT `+operationColumns+` FROM operations ORDER BY id DESC LIMIT ?`, limit,
	)
	if err != nil {
		return nil, fmt.Errorf("list operations: %w", err)
	}
	defer rows.Close()
	var out []Operation
	for rows.Next() {
		o, err := scanOperation(rows)
		if err != nil {
			return nil, fmt.Errorf("scan operation: %w", err)
		}
		out = append(out, o)
	}
	return out, rows.Err()
}
