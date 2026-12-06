package app_test

import (
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/fsnotify/fsnotify"
	"github.com/scullxbones/armature/internal/materialize"
	"github.com/scullxbones/armature/internal/portfake"
	"github.com/scullxbones/armature/internal/tui/app"
)

func TestInitialScreenIsDAGTree(t *testing.T) {
	t.Parallel()
	m := app.New(portfake.IO(), "/tmp/issues", "/tmp/issues/state/.tui", "default")
	if m.CurrentScreen() != app.ScreenDAGTree {
		t.Errorf("initial screen = %v, want ScreenDAGTree", m.CurrentScreen())
	}
}

func TestScreenSwitchByNumber(t *testing.T) {
	t.Parallel()
	m := app.New(portfake.IO(), "/tmp/issues", "/tmp/issues/state/.tui", "default")
	for key, want := range map[string]app.ScreenID{
		"1": app.ScreenDAGTree,
		"2": app.ScreenWorkers,
		"3": app.ScreenValidate,
		"4": app.ScreenSources,
	} {
		updated, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(key)})
		next, ok := updated.(app.Model)
		if !ok {
			t.Fatalf("key %q: Update returned %T, want app.Model", key, updated)
		}
		got := next.CurrentScreen()
		if got != want {
			t.Errorf("key %q: screen = %v, want %v", key, got, want)
		}
	}
}

func TestSetStatePropagates(t *testing.T) {
	t.Parallel()
	m := app.New(portfake.IO(), "/tmp/issues", "/tmp/issues/state/.tui", "default")
	state := &materialize.State{Issues: map[string]*materialize.Issue{
		"T1": {ID: "T1", Status: "open"},
	}}
	m = m.WithState(state)
	v := m.View()
	if !strings.Contains(v, "[1]") {
		t.Errorf("nav bar missing screen tab, got: %q", v)
	}
}

func TestNavBarShowsValidateBadgeWhenErrors(t *testing.T) {
	t.Parallel()
	m := app.New(portfake.IO(), "/tmp/issues", "/tmp/issues/state/.tui", "default")
	state := &materialize.State{Issues: map[string]*materialize.Issue{
		"T1": {ID: "T1", Status: "open"},
	}}
	m = m.WithState(state).WithValidateErrors(3)
	nav := m.NavBar()
	if !strings.Contains(nav, "⚠3") {
		t.Errorf("nav bar missing error badge, got: %q", nav)
	}
}

func TestNavBar_BrandIsArmTui_REQ_BUG_1783480206(t *testing.T) {
	t.Parallel()
	m := app.New(portfake.IO(), "/tmp/issues", "/tmp/issues/state/.tui", "worker-xyz")
	nav := m.NavBar()
	if !strings.Contains(nav, "arm tui · worker-xyz") {
		t.Errorf("nav brand must name arm tui, got: %q", nav)
	}
	if strings.Contains(nav, "trls") {
		t.Errorf("nav must not retain pre-rename trls brand, got: %q", nav)
	}
}

func TestQuitKey(t *testing.T) {
	t.Parallel()
	m := app.New(portfake.IO(), "/tmp/issues", "/tmp/issues/state/.tui", "default")
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("q")})
	if cmd == nil {
		t.Error("q should return a quit command")
	}
}

func TestInitIncludesInitialRefresh(t *testing.T) {
	t.Parallel()
	m := app.New(portfake.IO(), "/tmp/issues", "/tmp/issues/state/.tui", "default")
	cmd := m.Init()
	if cmd == nil {
		t.Fatal("Init() returned nil cmd")
	}

	msg := cmd()
	batch, ok := msg.(tea.BatchMsg)
	if !ok {
		t.Fatalf("Init() should return tea.BatchMsg, got %T", msg)
	}

	found := false
	for _, c := range batch {
		if c == nil {
			continue
		}
		ch := make(chan tea.Msg, 1)
		go func(cmd tea.Cmd) { ch <- cmd() }(c)
		select {
		case result := <-ch:
			if _, ok := result.(app.RefreshMsg); ok {
				found = true
			}
		case <-time.After(200 * time.Millisecond):
		}
		if found {
			break
		}
	}
	if !found {
		t.Error("Init() should include a command that sends RefreshMsg for initial state load")
	}
}

func TestLiveModeRefreshMsgRestartsListener(t *testing.T) {
	t.Parallel()
	m := app.New(portfake.IO(), "/tmp/issues", "/tmp/issues/state/.tui", "default")

	w, err := fsnotify.NewWatcher()
	if err != nil {
		t.Skip("fsnotify not available:", err)
	}
	defer func() {
		if err := w.Close(); err != nil {
			t.Errorf("close watcher: %v", err)
		}
	}()

	updated, _ := m.Update(app.WatcherReadyMsg{Watcher: w})
	live, ok := updated.(app.Model)
	if !ok {
		t.Fatalf("Update returned %T, want app.Model", updated)
	}
	m = live

	_, cmd := m.Update(app.RefreshMsg{})
	if cmd == nil {
		t.Fatal("Update(RefreshMsg{}) returned nil cmd in live mode")
	}
	msg := cmd()
	if _, ok := msg.(tea.BatchMsg); !ok {
		t.Errorf("RefreshMsg in live mode should return tea.BatchMsg (doRefresh + listener restart), got %T", msg)
	}
}
