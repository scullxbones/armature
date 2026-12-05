package dagtree

import (
	"strings"
	"testing"

	"github.com/scullxbones/armature/internal/materialize"
	"github.com/stretchr/testify/require"
)

func TestFilterHidesNonMatchingNodes(t *testing.T) {
	t.Parallel()
	screen := New()
	screen.SetSize(120, 40)
	state := materialize.NewState()
	for _, issue := range []*materialize.Issue{
		{ID: "E1", Type: "epic", Status: "open", Title: "Epic"},
		{ID: "E1-S1", Type: "story", Status: "open", Title: "visible", Parent: "E1"},
		{ID: "E1-S2", Type: "story", Status: "open", Title: "hidden", Parent: "E1"},
	} {
		copied := *issue
		state.Issues[issue.ID] = &copied
	}
	screen.SetState(state)
	m, ok := screen.(*model)
	require.True(t, ok)
	m.withFilter("visible")
	v := screen.View()
	if strings.Contains(v, "hidden") {
		t.Errorf("filter should hide non-matching nodes; got:\n%s", v)
	}
	if !strings.Contains(v, "E1") {
		t.Errorf("filter should keep ancestors visible; got:\n%s", v)
	}
}
