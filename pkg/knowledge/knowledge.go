// Package knowledge provides a SQLite-backed runbook store for optimization
// configurations. Each node uses it to retrieve workload-specific tuning runbooks.
package knowledge

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"

	"github.com/khalid/omninode/pkg/cgroup"
	"github.com/khalid/omninode/pkg/sysctl"
	"gopkg.in/yaml.v3"
	_ "modernc.org/sqlite"
)

// Runbook represents an optimization runbook with tuning parameters for a
// specific workload.
type Runbook struct {
	ID          string
	Title       string
	Description string
	Labels      map[string]string
	EBPFSrc     string
	SysctlPatch []sysctl.Param
	CGroupPatch cgroup.Config
}

// runbookRow is the database representation of a runbook.
type runbookRow struct {
	ID               string
	Title            string
	Description      string
	LabelsJSON       string
	EBPFSrc          string
	SysctlPatchJSON  string
	CGroupPatchJSON  string
	CompromisedNodes string
}

// KB is a knowledge base backed by a SQLite database.
type KB struct {
	db *sql.DB
}

// Open opens (or creates) a SQLite database at the given path and returns a KB
// handle. The runbooks table is created if it does not exist.
func Open(path string) (*KB, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("knowledge open: %w", err)
	}

	if err := db.Ping(); err != nil {
		return nil, fmt.Errorf("knowledge ping: %w", err)
	}

	schema := `
	CREATE TABLE IF NOT EXISTS runbooks (
		id              TEXT PRIMARY KEY,
		title           TEXT NOT NULL DEFAULT '',
		description     TEXT NOT NULL DEFAULT '',
		labels          TEXT NOT NULL DEFAULT '{}',
		ebpf_src        TEXT NOT NULL DEFAULT '',
		sysctl_params   TEXT NOT NULL DEFAULT '[]',
		cgroup_config   TEXT NOT NULL DEFAULT '{}',
		compromised_nodes TEXT NOT NULL DEFAULT '[]'
	);`
	if _, err := db.Exec(schema); err != nil {
		return nil, fmt.Errorf("knowledge create table: %w", err)
	}

	return &KB{db: db}, nil
}

// Close closes the underlying database connection.
func (kb *KB) Close() error {
	return kb.db.Close()
}

// ---------------------------------------------------------------------------
// YAML manifest types
// ---------------------------------------------------------------------------

type manifest struct {
	Runbooks []manifestRunbook `yaml:"runbooks"`
}

type manifestRunbook struct {
	ID          string            `yaml:"id"`
	Title       string            `yaml:"title"`
	Description string            `yaml:"description"`
	Labels      map[string]string `yaml:"labels"`
	EBPFSrc     string            `yaml:"ebpf_src"`
	Sysctl      []sysctl.Param    `yaml:"sysctl"`
	CGroup      cgroup.Config     `yaml:"cgroup"`
}

// Bootstrap reads a YAML manifest file from manifestPath, reads each referenced
// eBPF source file relative to the manifest's directory, and inserts all runbooks
// into the database. Existing runbooks with the same ID are replaced.
func (kb *KB) Bootstrap(manifestPath string) error {
	data, err := os.ReadFile(manifestPath)
	if err != nil {
		return fmt.Errorf("knowledge bootstrap read manifest: %w", err)
	}

	var m manifest
	if err := yaml.Unmarshal(data, &m); err != nil {
		return fmt.Errorf("knowledge bootstrap parse manifest: %w", err)
	}

	for _, mr := range m.Runbooks {
		r := Runbook{
			ID:          mr.ID,
			Title:       mr.Title,
			Description: mr.Description,
			Labels:      mr.Labels,
			EBPFSrc:     mr.EBPFSrc,
			SysctlPatch: mr.Sysctl,
			CGroupPatch: mr.CGroup,
		}

		row, err := runbookToRow(r)
		if err != nil {
			return fmt.Errorf("knowledge bootstrap encode %s: %w", r.ID, err)
		}

		query := `INSERT OR REPLACE INTO runbooks
			(id, title, description, labels, ebpf_src, sysctl_params, cgroup_config, compromised_nodes)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)`
		if _, err := kb.db.Exec(query, row.ID, row.Title, row.Description,
			row.LabelsJSON, row.EBPFSrc, row.SysctlPatchJSON, row.CGroupPatchJSON, row.CompromisedNodes); err != nil {
			return fmt.Errorf("knowledge bootstrap insert %s: %w", r.ID, err)
		}
	}

	return nil
}

// Query finds the best-matching runbook for the given set of label queries.
// Scoring is based on simple label overlap: score = matches / total_query_labels.
// Returns nil if no runbook has a score >= 0.6.
func (kb *KB) Query(labels map[string]string, nodeID string) *Runbook {
	query := `SELECT id, title, description, labels, ebpf_src, sysctl_params, cgroup_config, compromised_nodes
		FROM runbooks`
	rows, err := kb.db.Query(query)
	if err != nil {
		return nil
	}
	defer rows.Close()

	var bestRunbook *Runbook
	bestScore := 0.0

	totalQueryLabels := len(labels)
	if totalQueryLabels == 0 {
		return nil
	}

	for rows.Next() {
		var row runbookRow
		if err := rows.Scan(&row.ID, &row.Title, &row.Description,
			&row.LabelsJSON, &row.EBPFSrc, &row.SysctlPatchJSON, &row.CGroupPatchJSON, &row.CompromisedNodes); err != nil {
			continue
		}

		// Skip if the runbook is compromised for this node.
		var compromised []string
		if err := json.Unmarshal([]byte(row.CompromisedNodes), &compromised); err == nil {
			if contains(compromised, nodeID) {
				continue
			}
		}

		// Decode the runbook's labels.
		var runbookLabels map[string]string
		if err := json.Unmarshal([]byte(row.LabelsJSON), &runbookLabels); err != nil {
			continue
		}

		// Count matching labels.
		matches := 0
		for qk, qv := range labels {
			if rv, ok := runbookLabels[qk]; ok && rv == qv {
				matches++
			}
		}

		score := float64(matches) / float64(totalQueryLabels)

		// Round to avoid floating-point comparison issues.
		score = math.Round(score*100) / 100

		if score > bestScore {
			bestScore = score
			rb, err := rowToRunbook(row)
			if err != nil {
				continue
			}
			bestRunbook = &rb
		}
	}

	if bestScore < 0.6 {
		return nil
	}

	return bestRunbook
}

// MarkCompromised marks a runbook as compromised for the given node ID.
// Subsequent queries for that node will not return this runbook.
func (kb *KB) MarkCompromised(runbookID string, nodeID string) error {
	// Read current compromised_nodes list.
	var compromisedJSON string
	query := `SELECT compromised_nodes FROM runbooks WHERE id = ?`
	if err := kb.db.QueryRow(query, runbookID).Scan(&compromisedJSON); err != nil {
		return fmt.Errorf("knowledge mark compromised find %s: %w", runbookID, err)
	}

	var compromised []string
	if err := json.Unmarshal([]byte(compromisedJSON), &compromised); err != nil {
		return fmt.Errorf("knowledge mark compromised parse %s: %w", runbookID, err)
	}

	// Only add if not already present.
	if !contains(compromised, nodeID) {
		compromised = append(compromised, nodeID)
	}

	updated, err := json.Marshal(compromised)
	if err != nil {
		return fmt.Errorf("knowledge mark compromised marshal %s: %w", runbookID, err)
	}

	if _, err := kb.db.Exec(`UPDATE runbooks SET compromised_nodes = ? WHERE id = ?`,
		string(updated), runbookID); err != nil {
		return fmt.Errorf("knowledge mark compromised update %s: %w", runbookID, err)
	}

	return nil
}

// ---------------------------------------------------------------------------
// Internal helpers
// ---------------------------------------------------------------------------

// runbookToRow converts a Runbook to its database row representation.
func runbookToRow(r Runbook) (runbookRow, error) {
	labelsJSON, err := json.Marshal(r.Labels)
	if err != nil {
		return runbookRow{}, fmt.Errorf("marshal labels: %w", err)
	}

	sysctlJSON, err := json.Marshal(r.SysctlPatch)
	if err != nil {
		return runbookRow{}, fmt.Errorf("marshal sysctl: %w", err)
	}

	cgroupJSON, err := json.Marshal(r.CGroupPatch)
	if err != nil {
		return runbookRow{}, fmt.Errorf("marshal cgroup: %w", err)
	}

	return runbookRow{
		ID:              r.ID,
		Title:           r.Title,
		Description:     r.Description,
		LabelsJSON:      string(labelsJSON),
		EBPFSrc:         r.EBPFSrc,
		SysctlPatchJSON: string(sysctlJSON),
		CGroupPatchJSON: string(cgroupJSON),
		CompromisedNodes: "[]",
	}, nil
}

// rowToRunbook converts a database row back into a Runbook.
func rowToRunbook(row runbookRow) (Runbook, error) {
	var r Runbook
	r.ID = row.ID
	r.Title = row.Title
	r.Description = row.Description

	if err := json.Unmarshal([]byte(row.LabelsJSON), &r.Labels); err != nil {
		return r, fmt.Errorf("unmarshal labels: %w", err)
	}
	r.EBPFSrc = row.EBPFSrc

	if err := json.Unmarshal([]byte(row.SysctlPatchJSON), &r.SysctlPatch); err != nil {
		return r, fmt.Errorf("unmarshal sysctl: %w", err)
	}

	if err := json.Unmarshal([]byte(row.CGroupPatchJSON), &r.CGroupPatch); err != nil {
		return r, fmt.Errorf("unmarshal cgroup: %w", err)
	}

	return r, nil
}

// contains checks if a string slice contains a target string.
func contains(slice []string, target string) bool {
	for _, s := range slice {
		if s == target {
			return true
		}
	}
	return false
}

// EnsureDir creates the directory for the given file path if it does not exist.
func EnsureDir(path string) error {
	dir := filepath.Dir(path)
	return os.MkdirAll(dir, 0o755)
}
