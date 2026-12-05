package cmd

import (
	"bytes"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

// plainBoard is a board on an unstarted plain spinner writing to buf, so
// the test decides when the display renders (renderPlain).
func plainBoard(buf *bytes.Buffer) *syncBoard {
	clock := &fakeClock{t: time.Date(2026, time.December, 5, 6, 0, 0, 0, time.UTC)}
	return &syncBoard{sp: plainSpinner(buf, clock)}
}

func (b *syncBoard) message() string {
	b.sp.mu.Lock()
	defer b.sp.mu.Unlock()
	return b.sp.message
}

// Slots show in step order whatever order they were added in, and a Yahoo
// token warning reported by several of them shows once, below them.
func TestSyncBoard_SlotsInStepOrderWarningOnce(t *testing.T) {
	var buf bytes.Buffer
	b := plainBoard(&buf)
	warning := formatYahooTokenWarning("http://login")

	late := b.Slot(5)
	early := b.Slot(1)
	late.SetStatus("import 50%", warning)
	early.SetStatus("fetch 10%", warning)

	assert.Equal(t, "fetch 10%\nimport 50%\n"+warning, b.message())
}

// An ended slot leaves the display and is printed above it once, as its
// final state; a status it gets afterwards is ignored.
func TestSyncBoard_EndedSlotIsPrintedOnce(t *testing.T) {
	var buf bytes.Buffer
	b := plainBoard(&buf)
	done := b.Slot(0)
	running := b.Slot(1)
	done.SetStatus("fetch done", "")
	running.SetStatus("import 50%", "")

	done.Stop()
	done.Cancel()
	done.SetStatus("late", "")

	assert.Equal(t, "fetch done\n", buf.String())
	assert.Equal(t, "import 50%", b.message())

	running.Cancel()
	assert.Equal(t, "fetch done\nimport 50%\n", buf.String(), "an interrupted slot's last status is printed too")
	assert.Empty(t, b.message())
	b.sp.renderPlain()
	assert.Equal(t, "fetch done\nimport 50%\n", buf.String(), "an empty display writes no line")
}

// A slot that never got a status prints nothing when it ends.
func TestSyncBoard_SlotWithoutStatusPrintsNothing(t *testing.T) {
	var buf bytes.Buffer
	b := plainBoard(&buf)

	b.Slot(0).Stop()

	assert.Empty(t, buf.String())
}

func TestSyncBoard_PrintlnWritesAPlainLine(t *testing.T) {
	var buf bytes.Buffer
	b := plainBoard(&buf)

	b.Println("✗ seasons import failed: " + SpinnerPlaceholder + "boom")

	assert.Equal(t, "✗ seasons import failed: boom\n", buf.String())
}

// Close on a started board erases the display and writes nothing more off a
// terminal.
func TestSyncBoard_CloseWritesNothingOffTerminal(t *testing.T) {
	var buf bytes.Buffer
	b := newSyncBoard(&buf)

	b.Close()

	assert.Equal(t, "Starting...\n", buf.String())
}
