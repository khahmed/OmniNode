// Package policy provides OPA/Rego-based verification gates for mutation
// operations. Used by the Verification & Guardrail Engine to enforce
// policies before altering host state.
package policy

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/khalid/omninode/pkg/workload"
	"github.com/open-policy-agent/opa/rego"
)

// Engine evaluates Rego policies to determine if an action is allowed.
type Engine struct {
	allowQuery rego.PreparedEvalQuery
	denyQuery  rego.PreparedEvalQuery
}

// New creates a policy engine that loads rego policies from a directory.
// It returns an error if the directory does not exist or contains no .rego files.
func New(policyDir string) (*Engine, error) {
	info, err := os.Stat(policyDir)
	if err != nil {
		return nil, fmt.Errorf("policy: cannot access policy directory %q: %w", policyDir, err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("policy: %q is not a directory", policyDir)
	}

	entries, err := os.ReadDir(policyDir)
	if err != nil {
		return nil, fmt.Errorf("policy: cannot read directory %q: %w", policyDir, err)
	}

	var regoFiles []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".rego") {
			regoFiles = append(regoFiles, filepath.Join(policyDir, e.Name()))
		}
	}
	if len(regoFiles) == 0 {
		return nil, fmt.Errorf("policy: no .rego files found in %q", policyDir)
	}

	var modules []func(*rego.Rego)
	for _, f := range regoFiles {
		data, err := os.ReadFile(f)
		if err != nil {
			return nil, fmt.Errorf("policy: cannot read %q: %w", f, err)
		}
		modules = append(modules, rego.Module(f, string(data)))
	}

	allowQuery, err := rego.New(
		append(modules,
			rego.Query("data.omninode.mutation.allow"),
		)...,
	).PrepareForEval(context.Background())
	if err != nil {
		return nil, fmt.Errorf("policy: failed to prepare allow query: %w", err)
	}

	denyQuery, err := rego.New(
		append(modules,
			rego.Query("data.omninode.mutation.deny"),
		)...,
	).PrepareForEval(context.Background())
	if err != nil {
		return nil, fmt.Errorf("policy: failed to prepare deny query: %w", err)
	}

	return &Engine{allowQuery: allowQuery, denyQuery: denyQuery}, nil
}

// Evaluate checks if a given action is allowed for a workload.
// Returns (allowed, reason, error).
// On evaluation failure it returns (false, error) — fail closed.
func (e *Engine) Evaluate(wl workload.Workload, action string) (bool, string, error) {
	if e == nil {
		return false, "", fmt.Errorf("policy: engine not initialized")
	}

	input := map[string]interface{}{
		"workload": map[string]interface{}{
			"id":     wl.Id,
			"labels": wl.Labels,
		},
		"action": action,
	}

	// First, check if deny rules match.
	denyResults, err := e.denyQuery.Eval(context.Background(), rego.EvalInput(input))
	if err != nil {
		return false, "", fmt.Errorf("policy: deny evaluation error: %w", err)
	}
	for _, r := range denyResults {
		for _, expr := range r.Expressions {
			if v, ok := expr.Value.(bool); ok && v {
				return false, "denied by policy", nil
			}
		}
	}

	// Then, check if allow rules match.
	allowResults, err := e.allowQuery.Eval(context.Background(), rego.EvalInput(input))
	if err != nil {
		return false, "", fmt.Errorf("policy: allow evaluation error: %w", err)
	}
	for _, r := range allowResults {
		for _, expr := range r.Expressions {
			if v, ok := expr.Value.(bool); ok && v {
				return true, "allowed by policy", nil
			}
		}
	}

	return false, "deny by default: no matching allow rule", nil
}
