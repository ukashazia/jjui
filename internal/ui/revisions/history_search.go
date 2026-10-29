package revisions

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/idursun/jjui/internal/screen"
	"github.com/idursun/jjui/internal/ui/common"
	"github.com/idursun/jjui/internal/ui/intents"
)

const historySearchRevset = "all()"

type historySearchSession struct {
	revset   string
	revision string
	cursor   int
}

type historySearch struct {
	start    int
	next     int
	backward bool
}

func (m *Model) startHistorySearch(query string) tea.Cmd {
	if query == "" {
		return m.clearHistorySearch()
	}
	m.quickSearch = strings.ToLower(query)
	if m.searchSession == nil {
		m.searchSession = &historySearchSession{revset: m.context.CurrentRevset, cursor: m.cursor}
		if selected := m.SelectedRevision(); selected != nil {
			m.searchSession.revision = selected.GetChangeId()
		}
		m.context.CurrentRevset = historySearchRevset
		m.pendingSearch = &historySearch{}
		return m.refresh(intents.Refresh{KeepSelections: true})
	}
	return m.seekHistorySearch(0, false)
}

func (m *Model) clearHistorySearch() tea.Cmd {
	m.quickSearch = ""
	m.pendingSearch = nil
	if m.searchSession == nil {
		return nil
	}
	session := m.searchSession
	m.searchSession = nil
	// Do not overwrite a revset the user has explicitly chosen since searching.
	if m.context.CurrentRevset != historySearchRevset {
		return nil
	}
	m.context.CurrentRevset = session.revset
	cmd := m.refresh(intents.Refresh{KeepSelections: true, SelectedRevision: session.revision})
	// The restored selection may be beyond the first batch, even when the
	// search matched near the top of the expanded graph.
	m.pendingReload.minimumRows = session.cursor + 1
	return cmd
}

func (m *Model) seekHistorySearch(start int, backward bool) tea.Cmd {
	if m.quickSearch == "" {
		return nil
	}
	m.pendingSeek = nil
	m.pendingSearch = &historySearch{start: start, next: start, backward: backward}
	// Rows from the previous graph are still displayed until the new load arrives.
	if m.pendingReload.tag != 0 {
		return nil
	}
	return m.continueHistorySearch()
}

func (m *Model) continueHistorySearch() tea.Cmd {
	search := m.pendingSearch
	if search == nil {
		return nil
	}
	index := -1
	if search.backward {
		if search.next >= 0 {
			index = m.searchRange(0, min(search.next+1, len(m.rows)), true)
			search.next = -1
		}
	} else {
		index = m.searchRange(min(search.next, len(m.rows)), len(m.rows), false)
		search.next = len(m.rows)
	}
	if index < 0 {
		// Wait for EOF before wrapping because unseen rows may contain the next match.
		if m.hasMore {
			return m.requestMoreRows(m.tag.Load())
		}
		index = m.search(search.start, search.backward)
	}
	m.pendingSearch = nil
	if index >= 0 {
		// A reload may still be seeking the original revision or focused bookmark.
		m.pendingSeek = nil
		m.SetCursor(index)
		return nil
	}
	return intents.Invoke(intents.AddMessage{Text: fmt.Sprintf("No matches for %q in repository history", m.quickSearch)})
}

func (m *Model) searchRange(start, end int, backward bool) int {
	items := make([]screen.Searchable, end-start)
	for i := range items {
		items[i] = &m.rows[start+i]
	}
	first := 0
	if backward {
		first = len(items) - 1
	}
	if index := common.CircularSearch(items, m.quickSearch, first, -1, backward); index >= 0 {
		return start + index
	}
	return -1
}
