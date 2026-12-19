package memory

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"reflect"

	"github.com/sipeed/picoclaw/pkg/genui"
	"github.com/sipeed/picoclaw/pkg/providers"
	"github.com/sipeed/picoclaw/pkg/providers/messageutil"
	"github.com/sipeed/picoclaw/pkg/transcript"
)

type recordFilter uint8

const (
	allRecords recordFilter = iota
	modelRecords
	deliveryRecords
	positionRecords
)

// scanRecords is the one definition of a retained JSONL record. Offsets
// count physical nonempty lines, including malformed lines and deliveries.
func scanRecords(
	ctx context.Context,
	path string,
	skip int,
	filter recordFilter,
	visit func(int, transcript.Record) error,
) (int, bool, error) {
	f, err := os.Open(path)
	if os.IsNotExist(err) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, fmt.Errorf("memory: open jsonl: %w", err)
	}
	defer f.Close()
	count, err := scanReader(ctx, f, path, skip, filter, visit)
	return count, true, err
}

func scanReader(
	ctx context.Context,
	source io.Reader,
	name string,
	skip int,
	filter recordFilter,
	visit func(int, transcript.Record) error,
) (int, error) {
	return scanLines(ctx, source, skip, func(n int, line []byte) error {
		var r transcript.Record
		var err error
		switch filter {
		case modelRecords, positionRecords:
			// Decode only the presence of a delivery. Nested components can
			// be large, and JSON field order is not part of the format.
			header := struct {
				*transcript.Record
				Presentation *struct{} `json:"presentation"`
			}{Record: &r}
			err = json.Unmarshal(line, &header)
			if header.Presentation != nil {
				r.Presentation = &genui.Delta{}
			}
		case deliveryRecords:
			var entry struct {
				Presentation *genui.Delta `json:"presentation"`
			}
			err = json.Unmarshal(line, &entry)
			r.Presentation = entry.Presentation
		default:
			err = json.Unmarshal(line, &r)
		}
		if err != nil {
			log.Printf("memory: skipping corrupt line %d in %s: %v", n, filepath.Base(name), err)
			return nil
		}
		if filter == deliveryRecords && r.Presentation == nil || filter == modelRecords && r.Presentation != nil ||
			messageutil.IsTransientAssistantThoughtMessage(r.Message) {
			return nil
		}
		return visit(n, r)
	})
}

// scanLines is shared by the model, card replay and caption decoders.
// It owns the physical line numbers and context cancellation.
func scanLines(ctx context.Context, source io.Reader, skip int, visit func(int, []byte) error) (int, error) {
	return scanOffsets(ctx, source, skip, func(n int, _ int64, line []byte) error { return visit(n, line) })
}

// Use the scanner's consumed byte count, including CRLF and blank lines.
// Offsets refer to the original bytes even when a record is skipped.
func scanOffsets(ctx context.Context, source io.Reader, skip int, visit func(int, int64, []byte) error) (int, error) {
	scanner := bufio.NewScanner(source)
	var offset, next int64
	scanner.Split(func(data []byte, eof bool) (int, []byte, error) {
		n, line, err := bufio.ScanLines(data, eof)
		offset = next
		next += int64(n)
		return n, line, err
	})
	scanner.Buffer(make([]byte, 0, 64*1024), maxLineSize)
	n := 0
	for scanner.Scan() {
		if err := ctx.Err(); err != nil {
			return n, err
		}
		line := scanner.Bytes()
		if len(line) == 0 {
			continue
		}
		n++
		if n <= skip {
			continue
		}
		if err := visit(n, offset, line); err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return n, err
		}
	}
	if err := scanner.Err(); err != nil {
		return n, fmt.Errorf("memory: scan jsonl: %w", err)
	}
	return n, nil
}

func readRecords(path string, skip int) ([]transcript.Record, error) {
	var records []transcript.Record
	_, _, err := scanRecords(context.Background(), path, skip, allRecords, func(_ int, r transcript.Record) error {
		records = append(records, r)
		return nil
	})
	return records, err
}

func readMessages(path string, skip int) ([]providers.Message, error) {
	msgs, _, err := readMessagesFile(path, skip)
	return msgs, err
}

func readMessagesFile(path string, skip int) ([]providers.Message, bool, error) {
	msgs := []providers.Message{}
	_, found, err := scanRecords(
		context.Background(),
		path,
		skip,
		modelRecords,
		func(_ int, r transcript.Record) error {
			msg, _ := r.ForModel()
			msgs = append(msgs, msg)
			return nil
		},
	)
	return msgs, found, err
}

func scanRetainedMessageLines(path string) (int, []int, error) {
	var retained []int
	count, _, err := scanRecords(
		context.Background(),
		path,
		0,
		positionRecords,
		func(line int, r transcript.Record) error {
			if r.Presentation == nil {
				retained = append(retained, line)
			} else if len(retained) > 0 {
				retained[len(retained)-1] = line
			}
			return nil
		},
	)
	return count, retained, err
}

func endsAtRecordBoundary(f *os.File, size int64) (bool, error) {
	if size == 0 {
		return true, nil
	}
	var last [1]byte
	_, err := f.ReadAt(last[:], size-1)
	return last[0] == '\n', err
}

// recount restores the same summary that successive appends would produce.
// Only truncation needs the position of each retained line.
func (m *SessionMeta) recount(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	complete, err := endsAtRecordBoundary(f, info.Size())
	if err != nil {
		return err
	}
	m.Preview, m.MessageCount, m.DisplayCount = "", 0, new(int)
	m.PresentationVersion = 2
	m.GenUISequence = 0
	var replay genui.Replay
	source := io.NewSectionReader(f, 0, info.Size())
	count, err := scanReader(
		context.Background(),
		source,
		path,
		m.Skip,
		allRecords,
		func(_ int, r transcript.Record) error {
			if replayErr := replay.Retain(r.Presentation, true); replayErr != nil {
				return replayErr
			}
			m.observeMessage(r)
			return nil
		},
	)
	if err != nil {
		return err
	}
	skip := min(max(m.Skip, 0), count)
	if m.HistoryEpoch == "" || m.JournalBytes > info.Size() || skip != m.Skip {
		m.HistoryEpoch = rand.Text()
	}
	m.Skip, m.Count, m.JournalBytes, m.Unterminated = skip, count, info.Size(), !complete
	if count > 0 && m.CreatedAt.IsZero() {
		m.CreatedAt = info.ModTime()
	}
	if count > 0 && m.UpdatedAt.IsZero() {
		m.UpdatedAt = info.ModTime()
	}
	return nil
}

// ReadTranscript is shared by the control API and file-backed Web UI. A
// card update changes the row of its creation even across page boundaries.
func ReadTranscript(dir, key string, skip int) ([]transcript.Row, bool, error) {
	var rows []transcript.Row
	found, err := scanTranscript(
		context.Background(),
		sessionBasePath(dir, key)+".jsonl",
		skip,
		func(row transcript.Row) bool {
			rows = append(rows, row)
			return true
		},
	)
	return rows, found, err
}

// ScanTranscriptFile visits the final visible version of each row in creation
// order. Returning false stops the scan before decoding any more model messages.
func ScanTranscriptFile(ctx context.Context, path string, skip int, visit func(transcript.Row) bool) error {
	found, err := scanTranscript(ctx, path, skip, visit)
	if !found && err == nil {
		return os.ErrNotExist
	}
	return err
}

var deliveryFieldMarker = []byte(`"presentation"`)

func readDeliveryIndex(ctx context.Context, source io.Reader, path string, skip int) (transcript.DeliveryIndex, error) {
	var p transcript.DeliveryIndex
	_, err := scanLines(ctx, source, skip, func(position int, data []byte) error {
		// DeliveryIndex.Append ignores non-delivery records; skip decoding
		// ordinary prompt/assistant/tool payloads on the delivery pass.
		if !bytes.Contains(data, deliveryFieldMarker) && !bytes.Contains(data, []byte(`\u`)) {
			return nil
		}
		var caption transcript.CaptionRecord
		if err := json.Unmarshal(data, &caption); err != nil {
			log.Printf("memory: skipping corrupt line %d in %s: %v", position, filepath.Base(path), err)
			return nil
		}
		return p.Append(position, caption)
	})

	return p, err
}

// A second reader on the same file prefix resolves edits to earlier cards.
// It starts only when a delivery is encountered. Text, tools and attachments
// stay streaming and replies committed during the scan belong to the next read.
func scanTranscript(
	ctx context.Context,
	path string,
	skip int,
	visit func(transcript.Row) bool,
) (bool, error) {
	f, err := os.Open(path)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return true, err
	}
	reader := func() io.Reader { return io.NewSectionReader(f, 0, info.Size()) }
	var edits []transcript.Row
	loaded := false
	nextIndex := 0
	_, err = scanReader(ctx, reader(), path, skip, positionRecords, func(line int, r transcript.Record) error {
		index := nextIndex
		nextIndex++
		if r.Presentation == nil {
			if row, ok := r.ForTranscript(index); ok && !visit(row) {
				return io.EOF
			}
			return nil
		}
		if !loaded {
			p, cause := readDeliveryIndex(ctx, reader(), path, skip)
			if cause != nil {
				return cause
			}
			edits, loaded = p.Rows, true
		}
		for len(edits) > 0 && edits[0].Index == line {
			row := edits[0]
			edits = edits[1:]
			row.Index = index
			if (row.TurnStatus != "" || row.CardID != "" || row.Content != "" || len(row.Attachments) != 0 || len(row.Media) != 0) &&
				!visit(row) {
				return io.EOF
			}
		}
		return nil
	})
	return true, err
}

// A plain replacement may restore an unmodified prefix (rollback). An
// explicit compaction additionally selects a suffix. Match by position and
// verify the snapshot, so identical prompts cannot exchange private metadata.
func (s *JSONLStore) recordsForHistory(
	ctx context.Context,
	key string,
	skip int,
	history []providers.Message,
	edit *transcript.HistoryEdit,
	restoreArchive bool,
) ([]transcript.Record, error) {
	if len(history) == 0 && edit == nil && !restoreArchive {
		return nil, nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	var cards genui.Replay
	var published, retained *genui.Delta
	out := make([]transcript.Record, 0, len(history))
	source, target := 0, 0
	keep, matching := false, true
	compacting := edit != nil && edit.Start < edit.End
	_, _, err := scanRecords(ctx, s.jsonlPath(key), skip, allRecords, func(_ int, r transcript.Record) error {
		if d := r.Presentation; d != nil {
			// Leading deliveries before the first model message belong to
			// previously compacted turns; keep them across rollbacks and prunes.
			if source == 0 {
				keep = true
			}
			keepCreations := keep || compacting
			if d.Epoch == "" {
				if keepCreations {
					out = append(out, r)
				}
				return nil
			}
			published = d
			if edit != nil && edit.RevertCardsAfter != nil && source > *edit.RevertCardsAfter {
				return nil
			}
			// A rollback discards every revision after the restored prefix.
			// Context compaction retains live cards and canvases.
			if !keep && edit == nil {
				return nil
			}
			if err := cards.Retain(d, keepCreations); err != nil {
				return err
			}
			if keepCreations || len(d.Updated)+len(d.Deleted)+len(d.Evicted) > 0 {
				out = append(out, r)
				retained = d
			}
			return nil
		}

		keep = false
		index := source
		source++
		if edit != nil && index >= edit.Start && index < edit.End {
			if archived, ok := archiveMessage(r); ok {
				out = append(out, archived)
			}
			return nil
		}
		if target >= len(history) || !matching {
			return nil
		}
		next := history[target]
		original := r.Message
		if edit != nil && original.Role == "tool" {
			original.Content = next.Content
		}
		if !reflect.DeepEqual(original, next) {
			if edit != nil {
				return errors.New("memory: history changed during compaction")
			}
			matching = false
			return nil
		}
		r.Message = next
		out = append(out, r)
		target++
		keep = true
		return nil
	})
	if err != nil {
		return nil, err
	}
	if edit != nil && (source != edit.SourceCount || target != len(history)) {
		return nil, errors.New("memory: history changed during compaction")
	}
	for _, msg := range history[target:] {
		out = append(out, transcript.ModelRecord(msg))
	}
	if retained != nil {
		if _, err = cards.Snapshot(); err != nil {
			return nil, fmt.Errorf("memory: invalid retained card state: %w", err)
		}
		if retained.Epoch == published.Epoch && retained.Sequence < published.Sequence {
			out = append(out, transcript.Rollback(published))
		}
	}
	return out, nil
}

// Archive only the public body. Tool activity and reasoning have their own
// display rows and must not turn into assistant text when the calls are gone.
func archiveMessage(r transcript.Record) (transcript.Record, bool) {
	row, visible := r.ForTranscript(0)
	if !visible || (row.Role != "user" && row.Role != "assistant") {
		return transcript.Record{}, false
	}
	r.Message = row.Message
	if row.Role == "assistant" && len(row.VisibleCalls(false)) > 0 &&
		transcript.ToolCallExplanationDuplicatesContent(row.Content, row.ToolCalls) {
		r.Content = ""
	}
	r.ToolCalls, r.ReasoningContent = nil, ""
	r.Presentation = &genui.Delta{}
	return r, r.VisibleDelta() > 0
}

func encodeRecord(r transcript.Record) ([]byte, error) {
	line, err := json.Marshal(r)
	if err != nil {
		return nil, fmt.Errorf("memory: marshal session record: %w", err)
	}
	if len(line)+1 > maxLineSize {
		return nil, fmt.Errorf("memory: session record too large (%d bytes, maximum %d)", len(line)+1, maxLineSize)
	}
	return append(line, '\n'), nil
}
