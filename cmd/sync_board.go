package cmd

import (
	"io"
	"slices"
	"strings"
	"sync"
)

// progressView is where monitorWorkflow shows one workflow's progress: a
// status (its progress lines and a Yahoo token warning, empty when none),
// log output above it, and its end, completed (Stop) or not (Cancel).
type progressView interface {
	SetStatus(msg, warning string)
	PrintAbove(fn func())
	Stop()
	Cancel()
}

// syncBoard is sync's one progress display, shared by the steps running at
// once: each monitored workflow owns a slot, shown in step order, with the
// Yahoo token warning once below them. A slot that ends is printed above
// the display as its final state, so each step's outcome stays on screen
// (and in a non-terminal log) once.
type syncBoard struct {
	sp    *spinner
	mu    sync.Mutex
	slots []*boardSlot
}

// boardSlot is one workflow's part of a syncBoard.
type boardSlot struct {
	board   *syncBoard
	order   int
	message string
	warning string
	ended   bool
}

func newSyncBoard(out io.Writer) *syncBoard {
	return &syncBoard{sp: newThemedSpinner(out)}
}

// Slot adds a slot shown at order among the others (a step's index).
func (b *syncBoard) Slot(order int) progressView {
	s := &boardSlot{board: b, order: order}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.slots = append(b.slots, s)
	slices.SortStableFunc(b.slots, func(x, y *boardSlot) int { return x.order - y.order })
	b.refreshLocked()
	return s
}

// Println prints line above the display, permanently.
func (b *syncBoard) Println(line string) {
	b.sp.PrintFinal(line)
}

// Close erases the display; the slots that ended are already printed.
func (b *syncBoard) Close() {
	b.sp.Clear()
}

// refreshLocked sets the spinner message from the slots; b.mu is held.
func (b *syncBoard) refreshLocked() {
	var lines []string
	warning := ""
	for _, s := range b.slots {
		if s.message != "" {
			lines = append(lines, s.message)
		}
		if warning == "" {
			warning = s.warning
		}
	}
	if warning != "" {
		lines = append(lines, warning)
	}
	b.sp.SetMessage(strings.Join(lines, "\n"))
}

func (s *boardSlot) SetStatus(msg, warning string) {
	b := s.board
	b.mu.Lock()
	defer b.mu.Unlock()
	if s.ended {
		return
	}
	s.message, s.warning = msg, warning
	b.refreshLocked()
}

func (s *boardSlot) PrintAbove(fn func()) {
	s.board.sp.PrintAbove(fn)
}

// Stop ends the slot, printing its last status above the display.
func (s *boardSlot) Stop() { s.end() }

// Cancel ends the slot like Stop: the last status of a workflow that did not
// complete is its final state too.
func (s *boardSlot) Cancel() { s.end() }

func (s *boardSlot) end() {
	b := s.board
	b.mu.Lock()
	if s.ended {
		b.mu.Unlock()
		return
	}
	s.ended = true
	b.slots = slices.DeleteFunc(b.slots, func(o *boardSlot) bool { return o == s })
	b.refreshLocked()
	message := s.message
	b.mu.Unlock()
	if message != "" {
		b.sp.PrintFinal(message)
	}
}
