package dispatcher

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/songsong/arbor/backend/internal/domain"
)

func TestParseLegacyRunLogEntries(t *testing.T) {
	raw := strings.Join([]string{
		"[2026-12-10T10:00:00Z][system] Dispatching delivery",
		"[2026-12-10T10:00:01Z][stdout] [thought] inspecting the repository",
		" with more detail",
		"{\"nested\":true}",
		"[2026-12-10T10:00:02Z][stdout] [tool] Read src/main.ts (in_progress)",
		"[2026-12-10T10:00:03Z][stdout] [tool] Read src/main.ts (completed)",
		"[2026-12-10T10:00:04Z][stdout] [plan] updated execution plan",
		"[2026-12-10T10:00:05Z][stdout] [assistant] done",
		"[2026-12-10T10:00:06Z][stderr] boom",
	}, "\n")

	entries := parseLegacyRunLogEntries(raw)
	if len(entries) != 7 {
		t.Fatalf("expected 7 entries, got %d: %+v", len(entries), entries)
	}
	if entries[1].Kind != domain.RunLogKindThought || entries[1].Text != "inspecting the repository\n with more detail\n{\"nested\":true}" {
		t.Fatalf("unexpected thought entry: %+v", entries[1])
	}
	if entries[2].Kind != domain.RunLogKindTool || entries[2].Text != "Read src/main.ts" {
		t.Fatalf("unexpected tool entry: %+v", entries[2])
	}
	if status, _ := entries[2].Meta["status"].(string); status != "in_progress" {
		t.Fatalf("expected parsed tool status, got: %+v", entries[2].Meta)
	}
	if entries[3].Kind != domain.RunLogKindTool {
		t.Fatalf("expected tool update kind, got: %+v", entries[3])
	}
	if entries[4].Kind != domain.RunLogKindPlan {
		t.Fatalf("expected plan kind, got: %+v", entries[4])
	}
	if entries[5].Kind != domain.RunLogKindMessage || entries[5].Text != "done" {
		t.Fatalf("unexpected assistant entry: %+v", entries[5])
	}
	if entries[6].Kind != domain.RunLogKindStderr {
		t.Fatalf("expected stderr kind, got: %+v", entries[6])
	}
	if entries[0].Timestamp.IsZero() {
		t.Fatal("expected parsed timestamp")
	}
}

func TestParseStructuredRunLogEntries(t *testing.T) {
	entry := domain.RunLogChunk{
		RunID:   "run_1",
		AgentID: "agt_1",
		Stream:  "stdout",
		Kind:    domain.RunLogKindTool,
		Text:    "Edit app.tsx",
		Meta: map[string]any{
			"tool_call_id": "tool_1",
			"status":       "completed",
			"raw_input":    map[string]any{"path": "app.tsx"},
		},
		Timestamp: time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC),
	}
	raw, err := json.Marshal(entry)
	if err != nil {
		t.Fatalf("marshal entry: %v", err)
	}

	entries := parseStructuredRunLogEntries(string(raw) + "\n{\"partial\":")
	if len(entries) != 1 {
		t.Fatalf("expected partial lines to be skipped, got %+v", entries)
	}
	if entries[0].Kind != domain.RunLogKindTool || entries[0].Meta["tool_call_id"] != "tool_1" {
		t.Fatalf("unexpected parsed entry: %+v", entries[0])
	}
}

func TestFormatRunLogLine(t *testing.T) {
	ts := time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)
	line := formatRunLogLine(domain.RunLogKindTool, "stdout", "Read file", map[string]any{"status": "completed"}, ts)
	if line != "[2026-12-10T10:00:00Z][stdout] [tool] Read file (completed)\n" {
		t.Fatalf("unexpected raw log line: %q", line)
	}
	line = formatRunLogLine(domain.RunLogKindThought, "stdout", "thinking", nil, ts)
	if line != "[2026-12-10T10:00:00Z][stdout] [thought] thinking\n" {
		t.Fatalf("unexpected thought log line: %q", line)
	}
}

func TestCompactRunLogEntries(t *testing.T) {
	ts := time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)
	entries := []domain.RunLogChunk{
		{Kind: domain.RunLogKindMessage, Stream: "stdout", Text: "hello ", Timestamp: ts, Meta: map[string]any{"delta": true}},
		{Kind: domain.RunLogKindMessage, Stream: "stdout", Text: "world", Timestamp: ts, Meta: map[string]any{"delta": true}},
		{Kind: domain.RunLogKindThought, Stream: "stdout", Text: "think ", Timestamp: ts},
		{Kind: domain.RunLogKindThought, Stream: "stdout", Text: "more", Timestamp: ts},
		{Kind: domain.RunLogKindTool, Stream: "stdout", Text: "execute", Timestamp: ts, Meta: map[string]any{
			"tool_call_id": "tool_1", "title": "execute", "status": "pending",
		}},
		{Kind: domain.RunLogKindTool, Stream: "stdout", Text: "", Timestamp: ts, Meta: map[string]any{
			"tool_call_id": "tool_1", "status": "completed", "raw_output": "ok",
		}},
		{Kind: domain.RunLogKindMessage, Stream: "stdout", Text: "line one", Timestamp: ts},
		{Kind: domain.RunLogKindMessage, Stream: "stdout", Text: "line two", Timestamp: ts},
	}

	compacted := compactRunLogEntries(entries)
	if len(compacted) != 5 {
		t.Fatalf("expected 5 compacted entries, got %d: %+v", len(compacted), compacted)
	}
	if compacted[0].Text != "hello world" {
		t.Fatalf("expected delta messages to merge, got %q", compacted[0].Text)
	}
	if compacted[1].Text != "think more" {
		t.Fatalf("expected thoughts to merge, got %q", compacted[1].Text)
	}
	if status, _ := compacted[2].Meta["status"].(string); status != "completed" {
		t.Fatalf("expected tool update to merge status, got %+v", compacted[2].Meta)
	}
	if compacted[3].Text != "line one" || compacted[4].Text != "line two" {
		t.Fatalf("expected non-delta messages to stay separate, got %+v", compacted[3:])
	}
}

func TestRunLogBufferAndDirectGzipPersistence(t *testing.T) {
	dir := t.TempDir()
	gzTarget := filepath.Join(dir, "run_compact.jsonl.gz")
	ts := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)

	buf := newRunLogBuffer()
	chunks := []domain.RunLogChunk{
		{RunID: "run_compact", AgentID: "agt_1", AgentName: "dev", Stream: "stdout", Kind: domain.RunLogKindThought, Text: "step ", Meta: map[string]any{"delta": true}, Timestamp: ts},
		{RunID: "run_compact", AgentID: "agt_1", AgentName: "dev", Stream: "stdout", Kind: domain.RunLogKindThought, Text: "one", Meta: map[string]any{"delta": true}, Timestamp: ts},
		{RunID: "run_compact", AgentID: "agt_1", AgentName: "dev", Stream: "stdout", Kind: domain.RunLogKindMessage, Text: "hello ", Meta: map[string]any{"delta": true}, Timestamp: ts},
		{RunID: "run_compact", AgentID: "agt_1", AgentName: "dev", Stream: "stdout", Kind: domain.RunLogKindMessage, Text: "world", Meta: map[string]any{"delta": true}, Timestamp: ts},
		{RunID: "run_compact", AgentID: "agt_1", AgentName: "dev", Stream: "stdout", Kind: domain.RunLogKindTool, Text: "read", Meta: map[string]any{"tool_call_id": "t1", "status": "in_progress"}, Timestamp: ts},
		{RunID: "run_compact", AgentID: "agt_1", AgentName: "dev", Stream: "stdout", Kind: domain.RunLogKindTool, Text: "", Meta: map[string]any{"tool_call_id": "t1", "status": "completed"}, Timestamp: ts},
	}
	for _, c := range chunks {
		buf.Append(c)
	}

	snap := buf.Snapshot()
	if len(snap) != 3 {
		t.Fatalf("expected 3 compacted entries in memory, got %d: %+v", len(snap), snap)
	}
	if snap[0].Text != "step one" || snap[1].Text != "hello world" || snap[2].Meta["status"] != "completed" {
		t.Fatalf("unexpected in-memory compacted snapshot: %+v", snap)
	}

	// Ensure snapshot Meta is isolated from internal buffer state.
	snap[2].Meta["status"] = "mutated"
	if buf.Snapshot()[2].Meta["status"] != "completed" {
		t.Fatal("expected Snapshot to clone Meta maps")
	}

	// Verify redundant per-run fields are omitted on disk.
	raw, err := marshalStoredRunLogEntry(snap[0])
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Contains(string(raw), "run_compact") || strings.Contains(string(raw), "agt_1") {
		t.Fatalf("expected redundant per-run fields to be omitted on disk: %s", string(raw))
	}

	gzPath, err := writeCompactedRunLogFile(gzTarget, buf.Snapshot())
	if err != nil {
		t.Fatalf("writeCompactedRunLogFile: %v", err)
	}
	if gzPath != gzTarget {
		t.Fatalf("expected gz path %q, got %q", gzTarget, gzPath)
	}
	if _, err := os.Stat(strings.TrimSuffix(gzTarget, ".gz")); !os.IsNotExist(err) {
		t.Fatalf("expected no uncompressed .jsonl file to be created, got err=%v", err)
	}

	rawText, entries, err := readRunLogFile(gzPath)
	if err != nil {
		t.Fatalf("readRunLogFile: %v", err)
	}
	if len(entries) != 3 {
		t.Fatalf("expected 3 compacted entries, got %d: %+v", len(entries), entries)
	}
	if entries[0].Text != "step one" || entries[1].Text != "hello world" || entries[2].Meta["status"] != "completed" {
		t.Fatalf("unexpected compacted entries: %+v", entries)
	}
	if !strings.Contains(rawText, "[thought] step one") || !strings.Contains(rawText, "hello world") {
		t.Fatalf("expected rendered raw log text, got:\n%s", rawText)
	}
}

func TestRunLogBufferSoftCap(t *testing.T) {
	buf := &runLogBuffer{maxBytes: 128}
	ts := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)

	buf.Append(domain.RunLogChunk{Stream: "stdout", Kind: domain.RunLogKindMessage, Text: strings.Repeat("a", 100), Timestamp: ts})
	buf.Append(domain.RunLogChunk{Stream: "stdout", Kind: domain.RunLogKindMessage, Text: "dropped-1", Timestamp: ts})
	buf.Append(domain.RunLogChunk{Stream: "stdout", Kind: domain.RunLogKindMessage, Text: "dropped-2", Timestamp: ts})

	snap := buf.Snapshot()
	if len(snap) != 2 {
		t.Fatalf("expected 1 normal entry + 1 truncation notice, got %d: %+v", len(snap), snap)
	}
	if snap[1].Kind != domain.RunLogKindSystem || !strings.Contains(snap[1].Text, "memory limit") {
		t.Fatalf("expected truncation system notice, got %+v", snap[1])
	}
}

func TestRunLogBroadcasterCompactsAndThrottles(t *testing.T) {
	buf := newRunLogBuffer()
	var emitted []domain.RunLogChunk
	bc := newRunLogBroadcaster(buf, 500*time.Millisecond, func(entry domain.RunLogChunk) {
		emitted = append(emitted, entry)
	})
	ts := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)

	// Rapid streaming thought deltas: first emits immediately, middle ones are throttled.
	bc.Emit(domain.RunLogChunk{Stream: "stdout", Kind: domain.RunLogKindThought, Text: "step ", Timestamp: ts})
	bc.Emit(domain.RunLogChunk{Stream: "stdout", Kind: domain.RunLogKindThought, Text: "one ", Timestamp: ts.Add(time.Millisecond)})
	bc.Emit(domain.RunLogChunk{Stream: "stdout", Kind: domain.RunLogKindThought, Text: "done", Timestamp: ts.Add(2 * time.Millisecond)})
	if len(emitted) != 1 || emitted[0].Seq != 1 || emitted[0].Text != "step " {
		t.Fatalf("expected only initial thought chunk before flush, got %+v", emitted)
	}

	// Switching to a tool block must flush the final compacted thought first, then emit the tool.
	bc.Emit(domain.RunLogChunk{
		Stream: "stdout", Kind: domain.RunLogKindTool, Text: "read",
		Meta: map[string]any{"tool_call_id": "t1", "status": "in_progress"}, Timestamp: ts.Add(3 * time.Millisecond),
	})
	if len(emitted) != 3 {
		t.Fatalf("expected flushed thought + tool event (3 total), got %d: %+v", len(emitted), emitted)
	}
	if emitted[1].Seq != 1 || emitted[1].Text != "step one done" {
		t.Fatalf("expected flushed thought with full compacted text, got %+v", emitted[1])
	}
	if emitted[2].Seq != 2 || emitted[2].Kind != domain.RunLogKindTool || emitted[2].Meta["status"] != "in_progress" {
		t.Fatalf("expected tool start at seq 2, got %+v", emitted[2])
	}

	// Tool status update emits immediately with the same seq and merged metadata.
	bc.Emit(domain.RunLogChunk{
		Stream: "stdout", Kind: domain.RunLogKindTool, Text: "",
		Meta: map[string]any{"tool_call_id": "t1", "status": "completed", "raw_output": "ok"}, Timestamp: ts.Add(4 * time.Millisecond),
	})
	if len(emitted) != 4 || emitted[3].Seq != 2 || emitted[3].Meta["status"] != "completed" || emitted[3].Text != "read" {
		t.Fatalf("expected immediate merged tool completion at seq 2, got %+v", emitted)
	}

	// Trailing streaming message deltas should flush on Close().
	bc.Emit(domain.RunLogChunk{Stream: "stdout", Kind: domain.RunLogKindMessage, Text: "hello ", Meta: map[string]any{"delta": true}, Timestamp: ts.Add(5 * time.Millisecond)})
	bc.Emit(domain.RunLogChunk{Stream: "stdout", Kind: domain.RunLogKindMessage, Text: "world", Meta: map[string]any{"delta": true}, Timestamp: ts.Add(6 * time.Millisecond)})
	if len(emitted) != 5 {
		t.Fatalf("expected trailing delta to be throttled before Close, got %d", len(emitted))
	}
	bc.Close()
	if len(emitted) != 6 || emitted[5].Seq != 3 || emitted[5].Text != "hello world" {
		t.Fatalf("expected Close to flush final compacted message at seq 3, got %+v", emitted)
	}
}
