package revisions

import (
	"errors"
	"fmt"
	"os/exec"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/idursun/jjui/internal/config"
	"github.com/idursun/jjui/internal/jj"
	"github.com/idursun/jjui/internal/parser"
	"github.com/idursun/jjui/internal/ui/common"
	appContext "github.com/idursun/jjui/internal/ui/context"
	"github.com/idursun/jjui/internal/ui/intents"
	"github.com/idursun/jjui/test"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func batchedSearchModel(t *testing.T) *Model {
	t.Helper()
	m := New(test.NewTestContext(test.NewTestCommandRunner(t)))
	m.context.CurrentRevset = historySearchRevset
	m.searchSession = &historySearchSession{revset: "@"}
	m.updateGraphRows(searchableRows[:1], "first", true)
	m.offScreenRows = append([]parser.Row(nil), m.rows...)
	m.hasMore = true
	return m
}

func TestHistorySearchContinuesIntoUnloadedRows(t *testing.T) {
	m := batchedSearchModel(t)
	m.Update(common.QuickSearchMsg("THIRD"))
	require.NotNil(t, m.pendingSearch)

	test.SimulateModel(m, m.Update(appendRowsBatchMsg{rows: searchableRows[1:2], hasMore: true}))
	assert.Equal(t, "first", m.SelectedRevision().ChangeId)
	require.NotNil(t, m.pendingSearch)

	test.SimulateModel(m, m.Update(appendRowsBatchMsg{rows: searchableRows[2:]}))
	assert.Equal(t, "third", m.SelectedRevision().ChangeId)
	assert.Nil(t, m.pendingSearch)
}

func TestHistorySearchMatchTakesPrecedenceOverBookmarkReload(t *testing.T) {
	m := streamedModel(t, jumpLogRow("a", "main"))
	m.focusedObjectKind = textObjectBookmark
	m.Update(common.QuickSearchMsg("needle"))

	tag := m.tag.Load()
	m.offScreenRows = nil
	m.Update(appendRowsBatchMsg{rows: jumpRows(t, jumpLogRow("a", "")), hasMore: true, tag: tag})
	require.NotNil(t, m.pendingSeek)

	m.Update(appendRowsBatchMsg{rows: jumpRows(t, jumpLogRow("b", "needle")+jumpLogRow("c", "main")), tag: tag})
	assert.Equal(t, "b", m.SelectedRevision().GetChangeId())
	assert.Nil(t, m.pendingSeek)
}

func TestHistorySearchDoesNotWrapBeforeEOF(t *testing.T) {
	for _, backward := range []bool{false, true} {
		t.Run(fmt.Sprintf("backward=%t", backward), func(t *testing.T) {
			m := batchedSearchModel(t)
			m.quickSearch = "match"
			m.Update(intents.QuickSearchCycle{Reverse: backward})
			require.NotNil(t, m.pendingSearch)
			test.SimulateModel(m, m.Update(appendRowsBatchMsg{rows: searchableRows[1:2], hasMore: true}))
			if backward {
				assert.Equal(t, "first", m.SelectedRevision().ChangeId)
				require.NotNil(t, m.pendingSearch)
				test.SimulateModel(m, m.Update(appendRowsBatchMsg{rows: searchableRows[2:]}))
				assert.Equal(t, "third", m.SelectedRevision().ChangeId)
			} else {
				assert.Equal(t, "second", m.SelectedRevision().ChangeId)
			}
			assert.Nil(t, m.pendingSearch)
		})
	}
}

func TestHistorySearchWrapsAfterEOF(t *testing.T) {
	m := batchedSearchModel(t)
	m.quickSearch = "first"
	m.Update(intents.QuickSearchCycle{})
	require.NotNil(t, m.pendingSearch)
	test.SimulateModel(m, m.Update(appendRowsBatchMsg{rows: searchableRows[1:]}))
	assert.Equal(t, "first", m.SelectedRevision().ChangeId)
	assert.Nil(t, m.pendingSearch)
}

func TestHistorySearchReportsNoMatchOnlyAtEOF(t *testing.T) {
	m := batchedSearchModel(t)
	m.Update(common.QuickSearchMsg("missing"))
	require.NotNil(t, m.pendingSearch)
	var messages []string
	test.SimulateModel(m, m.Update(appendRowsBatchMsg{rows: searchableRows[1:]}), func(msg tea.Msg) {
		if message, ok := msg.(intents.AddMessage); ok {
			messages = append(messages, message.Text)
		}
	})
	assert.Equal(t, []string{`No matches for "missing" in repository history`}, messages)
	assert.Equal(t, "first", m.SelectedRevision().ChangeId)
	assert.Nil(t, m.pendingSearch)
}

func TestHistorySearchNewQueryReplacesPendingScan(t *testing.T) {
	m := batchedSearchModel(t)
	m.Update(common.QuickSearchMsg("third"))
	require.NotNil(t, m.pendingSearch)
	m.Update(common.QuickSearchMsg("second"))
	test.SimulateModel(m, m.Update(appendRowsBatchMsg{rows: searchableRows[1:2], hasMore: true}))
	assert.Equal(t, "second", m.SelectedRevision().ChangeId)
	assert.Nil(t, m.pendingSearch)
}

func TestHistorySearchClearRestoresRevsetAndIgnoresStaleBatch(t *testing.T) {
	m := batchedSearchModel(t)
	m.searchSession.revision = "first"
	m.Update(common.QuickSearchMsg("third"))
	oldTag := m.tag.Load()
	require.NotNil(t, m.Update(intents.RevisionsQuickSearchClear{}))
	assert.Equal(t, "@", m.context.CurrentRevset)
	assert.Equal(t, "first", m.pendingReload.selectedRevision)
	assert.Empty(t, m.quickSearch)
	assert.Nil(t, m.pendingSearch)
	m.requestInFlight = true
	assert.Nil(t, m.Update(appendRowsBatchMsg{tag: oldTag, rows: searchableRows[1:]}))
	assert.True(t, m.requestInFlight, "a stale batch must not clear the new stream's in-flight flag")
	assert.Len(t, m.rows, 1)
}

func TestHistorySearchExplicitRevsetChangeEndsSearch(t *testing.T) {
	m := batchedSearchModel(t)
	m.Update(common.QuickSearchMsg("third"))
	m.context.CurrentRevset = "bookmarks()"
	m.Update(intents.Refresh{})
	assert.Nil(t, m.searchSession)
	assert.Nil(t, m.pendingSearch)
	assert.Empty(t, m.quickSearch)
	assert.Nil(t, m.Update(intents.RevisionsQuickSearchClear{}))
	assert.Equal(t, "bookmarks()", m.context.CurrentRevset)
}

func TestHistorySearchQueriesAllHistoryWithoutLimit(t *testing.T) {
	if _, err := exec.LookPath("jj"); err != nil {
		t.Skip("jj is required")
	}
	dir := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("jj", args...)
		cmd.Dir = dir
		output, err := cmd.CombinedOutput()
		require.NoError(t, err, "%s", output)
	}
	run("git", "init")
	run("describe", "-m", "ancient needle")
	for i := range 8 {
		run("new", "-m", fmt.Sprintf("recent %d", i))
	}
	previousConfig := config.Current
	t.Cleanup(func() { config.Current = previousConfig })
	for _, batching := range []bool{true, false} {
		t.Run(fmt.Sprintf("batching=%t", batching), func(t *testing.T) {
			config.Current.Limit = 1
			config.Current.Revisions.LogBatching = batching
			config.Current.Revisions.LogBatchSize = 2
			config.Current.Revisions.Template = "builtin_log_compact"
			ctx := test.NewTestContext(&appContext.MainCommandRunner{Location: dir})
			ctx.CurrentRevset = "@"
			m := New(ctx)
			t.Cleanup(func() {
				if m.streamer != nil {
					m.streamer.Close()
				}
			})
			test.SimulateModel(m, m.Update(intents.Refresh{}))
			require.Len(t, m.rows, 1)
			originalRevision := m.SelectedRevision().GetChangeId()
			test.SimulateModel(m, m.Update(common.QuickSearchMsg("ancient needle")))
			assert.Equal(t, "all()", ctx.CurrentRevset)
			assert.Greater(t, len(m.rows), 8)
			require.NotNil(t, m.SelectedRevision())
			assert.Equal(t, m.cursor, m.search(0, false))
			assert.NotEqual(t, originalRevision, m.SelectedRevision().GetChangeId())
			assert.Nil(t, m.pendingSearch)
			test.SimulateModel(m, m.Update(intents.RevisionsQuickSearchClear{}))
			assert.Equal(t, "@", ctx.CurrentRevset)
			assert.Equal(t, originalRevision, m.SelectedRevision().GetChangeId())
			assert.Len(t, m.rows, 1)

			// Restore a deep selection after a match near the top of history.
			config.Current.Limit = 0
			ctx.CurrentRevset = "all()"
			test.SimulateModel(m, m.Update(intents.Refresh{}))
			for m.hasMore {
				test.SimulateModel(m, m.requestMoreRows(m.tag.Load()))
			}
			m.SetCursor(len(m.rows) - 2)
			originalRevision = m.SelectedRevision().GetChangeId()
			test.SimulateModel(m, m.Update(common.QuickSearchMsg("recent 7")))
			assert.Equal(t, 0, m.cursor)
			test.SimulateModel(m, m.Update(intents.RevisionsQuickSearchClear{}))
			assert.Equal(t, originalRevision, m.SelectedRevision().GetChangeId())
		})
	}
}

func TestHistorySearchIgnoresStaleLoadFailure(t *testing.T) {
	m := batchedSearchModel(t)
	m.tag.Store(2)
	m.Update(common.QuickSearchMsg("third"))
	assert.Nil(t, m.Update(updateRevisionsMsg{tag: 1, err: errors.New("old load failed")}))
	assert.Equal(t, "all()", m.context.CurrentRevset)
	assert.NotNil(t, m.pendingSearch)
	assert.NotNil(t, m.searchSession)
}

func TestHistorySearchLoadFailure(t *testing.T) {
	previousConfig := config.Current
	t.Cleanup(func() { config.Current = previousConfig })
	config.Current.Revisions.LogBatching = false
	runner := test.NewTestCommandRunner(t)
	runner.Expect(jj.Log("all()", 0, "")).SetError(errors.New("log failed"))
	runner.Expect(jj.Log("@", config.Current.Limit, ""))
	runner.Expect(jj.BookmarkListAll())
	runner.Expect(jj.TagListAll())
	runner.Expect(jj.GitRemoteList())
	m := New(test.NewTestContext(runner))
	m.context.CurrentRevset = "@"
	test.SimulateModel(m, m.Update(common.QuickSearchMsg("needle")))
	assert.False(t, m.isLoading)
	assert.Nil(t, m.pendingSearch)
	assert.Nil(t, m.searchSession)
	assert.Equal(t, "@", m.context.CurrentRevset)
	runner.Verify()
}
