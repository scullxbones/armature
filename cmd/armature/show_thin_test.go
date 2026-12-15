package main

import (
	"testing"

	"github.com/scullxbones/armature/internal/materialize"
	"github.com/scullxbones/armature/internal/snapshot"
	"github.com/stretchr/testify/require"
)

func TestShowIssueFactsSkipsNil_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	facts := showIssueFacts(&snapshot.Snapshot{
		Issues: map[string]*materialize.Issue{
			"keep": {ID: "keep", Title: "Kept", Status: "open"},
			"skip": nil,
		},
	})
	require.Equal(t, "Kept", facts["keep"].Title)
	_, ok := facts["skip"]
	require.False(t, ok)
}
