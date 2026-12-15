package importbf_test

import (
	"errors"
	"testing"

	"github.com/scullxbones/armature/internal/importbf"
	"github.com/scullxbones/armature/internal/ops"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRunDecidesImport_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	csvBody := []byte("id,title,type,parent,scope\nA,Alpha,story,,a.go\nB,Beta,task,A,\"b.go, c.go\"\n")
	jsonBody := []byte(`[{"id":"J","title":"Jay","type":"bug","parent":"A","scope":["j.go"]}]`)

	t.Run("csv dry-run human and json", func(t *testing.T) {
		t.Parallel()
		opened := 0
		line, err := importbf.Run("Issues.CSV", csvBody, "src", true, "human", func() (int64, string, func(ops.Op) error, error) {
			opened++
			return 0, "", nil, nil
		})
		require.NoError(t, err)
		assert.Equal(t, "dry-run: would import 2 items", line)
		assert.Equal(t, 0, opened)

		line, err = importbf.Run("dir/Issues.JSON", jsonBody, "", true, "json", nil)
		require.NoError(t, err)
		assert.Equal(t, `{"created":1,"dry_run":true,"issue_ids":["J"]}`, line)
	})

	t.Run("agent format stays human", func(t *testing.T) {
		t.Parallel()
		line, err := importbf.Run("a.csv", []byte("id,title\nA,Alpha\n"), "", true, "agent", nil)
		require.NoError(t, err)
		assert.Equal(t, "dry-run: would import 1 items", line)
	})

	t.Run("writes create then source link", func(t *testing.T) {
		t.Parallel()
		var got []ops.Op
		line, err := importbf.Run("a.csv", csvBody, "src-1", false, "human", func() (int64, string, func(ops.Op) error, error) {
			return 42, "worker-a", func(op ops.Op) error {
				got = append(got, op)
				return nil
			}, nil
		})
		require.NoError(t, err)
		assert.Equal(t, "imported 2 items", line)
		require.Len(t, got, 4)
		assert.Equal(t, ops.Op{
			Type: ops.OpCreate, TargetID: "A", Timestamp: 42, WorkerID: "worker-a",
			Payload: ops.Payload{Title: "Alpha", NodeType: "story", Scope: []string{"a.go"}},
		}, got[0])
		assert.Equal(t, ops.Op{
			Type: ops.OpSourceLink, TargetID: "A", Timestamp: 42, WorkerID: "worker-a",
			Payload: ops.Payload{SourceID: "src-1"},
		}, got[1])
		assert.Equal(t, ops.Op{
			Type: ops.OpCreate, TargetID: "B", Timestamp: 42, WorkerID: "worker-a",
			Payload: ops.Payload{Title: "Beta", NodeType: "task", Parent: "A", Scope: []string{"b.go", "c.go"}},
		}, got[2])
		assert.Equal(t, got[1].Type, got[3].Type)
		assert.Equal(t, "B", got[3].TargetID)
	})

	t.Run("no source link and json ids", func(t *testing.T) {
		t.Parallel()
		var got []ops.Op
		line, err := importbf.Run("a.json", jsonBody, "", false, "json", func() (int64, string, func(ops.Op) error, error) {
			return 7, "w", func(op ops.Op) error {
				got = append(got, op)
				return nil
			}, nil
		})
		require.NoError(t, err)
		assert.Equal(t, `{"created":1,"issue_ids":["J"]}`, line)
		require.Len(t, got, 1)
		assert.Equal(t, ops.OpCreate, got[0].Type)
	})

	t.Run("empty file json null versus dry-run array", func(t *testing.T) {
		t.Parallel()
		line, err := importbf.Run("empty.csv", []byte("id,title\n"), "", true, "json", nil)
		require.NoError(t, err)
		assert.Equal(t, `{"created":0,"dry_run":true,"issue_ids":[]}`, line)

		opened := 0
		line, err = importbf.Run("empty.json", []byte("[]"), "", false, "json", func() (int64, string, func(ops.Op) error, error) {
			opened++
			return 1, "w", nil, nil
		})
		require.NoError(t, err)
		assert.Equal(t, `{"created":0,"issue_ids":null}`, line)
		assert.Equal(t, 1, opened)
	})

	t.Run("rejects extension parse type and id before open", func(t *testing.T) {
		t.Parallel()
		opened := 0
		open := func() (int64, string, func(ops.Op) error, error) {
			opened++
			return 0, "", nil, errors.New("should not open")
		}
		_, err := importbf.Run("notes.TXT", []byte("x"), "", false, "human", open)
		require.EqualError(t, err, `unsupported file extension ".txt": use .csv or .json`)

		_, err = importbf.Run("bad.csv", []byte("id,title\n\"unterminated,x\n"), "", false, "human", open)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "parse file:")

		_, err = importbf.Run("bad.json", []byte("{"), "", false, "human", open)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "parse file:")

		_, err = importbf.Run("t.csv", []byte("id,title,type\nT,Title,nope\n"), "", false, "human", open)
		require.EqualError(t, err, `item T: invalid type "nope": valid types are epic, story, feature, task, bug`)

		_, err = importbf.Run("t.csv", []byte("id,title,type\n,Title,task\n"), "", false, "human", open)
		require.EqualError(t, err, "item : issue ID is required")

		_, err = importbf.Run("t.csv", []byte("id,title\nteam/task,Title\n"), "", false, "human", open)
		require.Error(t, err)
		assert.Contains(t, err.Error(), `item team/task:`)
		assert.Equal(t, 0, opened)
	})

	t.Run("empty type is allowed", func(t *testing.T) {
		t.Parallel()
		var got []ops.Op
		_, err := importbf.Run("t.csv", []byte("id,title,type\nT,Title,\n"), "", false, "human", func() (int64, string, func(ops.Op) error, error) {
			return 1, "w", func(op ops.Op) error {
				got = append(got, op)
				return nil
			}, nil
		})
		require.NoError(t, err)
		require.Len(t, got, 1)
		assert.Empty(t, got[0].Payload.NodeType)
	})

	t.Run("open error is returned", func(t *testing.T) {
		t.Parallel()
		want := errors.New("worker not initialized")
		_, err := importbf.Run("t.csv", []byte("id,title\nT,Title\n"), "src", false, "json", func() (int64, string, func(ops.Op) error, error) {
			return 0, "", nil, want
		})
		require.ErrorIs(t, err, want)
	})

	t.Run("append errors name the op and stop", func(t *testing.T) {
		t.Parallel()
		body := []byte("id,title\nA,Alpha\nB,Beta\n")
		boom := errors.New("disk")
		var got []string
		_, err := importbf.Run("t.csv", body, "src", false, "human", func() (int64, string, func(ops.Op) error, error) {
			return 1, "w", func(op ops.Op) error {
				got = append(got, op.Type+":"+op.TargetID)
				if op.Type == ops.OpCreate && op.TargetID == "B" {
					return boom
				}
				return nil
			}, nil
		})
		require.ErrorIs(t, err, boom)
		assert.EqualError(t, err, "emit create op for B: disk")
		assert.Equal(t, []string{"create:A", "source-link:A", "create:B"}, got)

		got = nil
		_, err = importbf.Run("t.csv", body, "src", false, "human", func() (int64, string, func(ops.Op) error, error) {
			return 1, "w", func(op ops.Op) error {
				got = append(got, op.Type+":"+op.TargetID)
				if op.Type == ops.OpSourceLink {
					return boom
				}
				return nil
			}, nil
		})
		require.ErrorIs(t, err, boom)
		assert.EqualError(t, err, "emit source-link op for A: disk")
		assert.Equal(t, []string{"create:A", "source-link:A"}, got)
	})

	t.Run("json escapes ids", func(t *testing.T) {
		t.Parallel()
		line, err := importbf.Run("t.csv", []byte("id,title\na<b,Title\n"), "", true, "json", nil)
		require.NoError(t, err)
		assert.Equal(t, `{"created":1,"dry_run":true,"issue_ids":["a\u003cb"]}`, line)
	})
}
