package main

import (
	"errors"
	"fmt"
)

// Tool arguments, stored job fields and reply fields for local test runs. Each kind of
// work keeps its own additions, so the shared MCP files stay short.
type checkArgs struct {
	TestTimeout int `json:"test_timeout_seconds"`
}

type checkRecord struct {
	TestTimeout      int      `json:",omitempty"`
	FailedBefore     []string `json:",omitempty"`
	FailedBeforeMore int      `json:",omitempty"`
	NewFailures      []string `json:",omitempty"`
	Deps             string   `json:",omitempty"`
}

const (
	minTestSeconds = 30
	maxTestSeconds = 1800
)

// acceptCheck checks the new arguments of one request and fills the job record.
// The returned value becomes part of the request fingerprint. nil adds nothing.
func (a *App) acceptCheck(req *toolArgs, parent *delegation, job *checkRecord) (any, error) {
	job.TestTimeout = req.TestTimeout
	if req.TestTimeout == 0 {
		// A revision keeps the limit of the job that it corrects.
		if req.Mode == "" && req.ID != "" && parent == nil {
			b, err := a.view()
			if err != nil {
				return nil, err
			}
			if prior := b.find(req.ID); prior != nil && prior.Delegate != nil {
				job.TestTimeout = prior.Delegate.TestTimeout
			}
		}
		return nil, nil
	}
	if req.Mode != "" {
		return nil, errors.New("test_timeout_seconds yalnızca kod içindir")
	}
	if req.TestTimeout < minTestSeconds || req.TestTimeout > maxTestSeconds {
		return nil, fmt.Errorf("test_timeout_seconds %d–%d olmalı", minTestSeconds, maxTestSeconds)
	}
	return object{"test_timeout_seconds": req.TestTimeout}, nil
}

func (d *delegation) checkFields(res object, t *taskItem) {
	if d.Mode != "" {
		return
	}
	if d.TestTimeout != 0 {
		res["test_timeout_seconds"] = d.TestTimeout
	}
	if len(d.FailedBefore) > 0 || d.FailedBeforeMore > 0 {
		res["failed_before"] = append([]string{}, d.FailedBefore...)
		if d.FailedBeforeMore > 0 {
			res["failed_before_more"] = d.FailedBeforeMore
		}
	}
	if len(d.NewFailures) > 0 {
		res["new_failures"] = d.NewFailures
	}
	if d.Deps != "" {
		res["deps"] = d.Deps
	}
}

func extendCheckTools(tools []object, props map[string]object) []object {
	for _, name := range []string{"neon_delegate", "neon_revise"} {
		props[name]["test_command"] = object{"type": "string", "maxLength": 512, "description": `Omit to discover tests. Up to 4 steps joined by &&, optional leading "cd folder". go, python -m unittest/pytest, node --test, npm/pnpm/yarn/bun test scripts, npx vitest/jest/mocha/tsc/eslint, cargo, dotnet. No shell. "none" runs nothing.`}
		props[name]["test_timeout_seconds"] = object{"type": "integer", "minimum": minTestSeconds, "maximum": maxTestSeconds, "description": "Per command, default 300. On timeout test_state is timeout and review continues."}
	}
	return tools
}
