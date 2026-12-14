package main

import (
	"testing"

	"github.com/scullxbones/armature/internal/ops"
	"github.com/stretchr/testify/require"
)

func TestDeriveScopeNilAncestorAfterValidation_REQ_THINCMD(t *testing.T) {
	t.Parallel()

	_, err := deriveScope(scopeInput{Head: " ", Boundary: "b"})
	require.EqualError(t, err, "promotion-ready: head SHA is required")

	_, err = deriveScope(scopeInput{Head: "h", Boundary: " "})
	require.EqualError(t, err, "promotion-ready: boundary SHA is required")

	_, err = deriveScope(scopeInput{Head: "h", Boundary: "b"})
	require.EqualError(t, err, "promotion-ready: ancestor check is required")

	_, err = deriveScope(scopeInput{
		Head: "h", Boundary: "b",
		Issues: []scopeIssue{{ID: "task-01", Status: ops.StatusDone, Base: "b", Tip: "t"}},
	})
	require.EqualError(t, err, "promotion-ready: ancestor check is required")
}
