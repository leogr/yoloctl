package controller

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// ReceiptWatchFrame is one line of control.receipts.watch: the operation list
// as control.receipts shows it, whether the durable history could be read,
// and, for the host, the controller's own notes.
type ReceiptWatchFrame struct {
	Operations      []WatchedOperation `json:"operations"`
	HistoryComplete bool               `json:"history_complete"`
	Note            string             `json:"note,omitempty"`
}

// WatchedOperation is one record of a watch frame.
type WatchedOperation struct {
	Receipt
	Source     string   `json:"source"`
	Historical *Receipt `json:"historical,omitempty"`
	NotStored  bool     `json:"not_stored,omitempty"`
	// Explanation is explainOutcome's fixed sentence, for the host only, as
	// control.status gives it.
	Explanation string `json:"explanation,omitempty"`
}

// receiptList runs under s.mu: every record of this space, the controller's
// summary and the reason the durable history is incomplete, if it is.
func (s *Server) receiptList() ([]operationView, string, error) {
	all, historyErr := s.operationViews()
	summary := explainHolds(s)
	var orphans []ImageOrphan
	orphanErr := s.nativeStorageFailure
	if orphanErr == nil {
		orphans, orphanErr = s.Receipts.ImageOrphans()
	}
	if orphanErr != nil {
		historyErr = errors.Join(historyErr, orphanErr)
	} else if len(orphans) != 0 {
		summary += fmt.Sprintf("%d abandoned image attempt(s) may still use CPU, memory or disk; their slots are free and no acknowledgment is required.\n", len(orphans))
	}
	return all, summary, historyErr
}

// watchFrame runs under s.mu. The handshake admitted the host or an operator
// box of this space, and both see every record of this space. The notes and
// explanations stay with the host, as they do for control.ping and
// control.status.
func (s *Server) watchFrame(p Principal) ReceiptWatchFrame {
	all, summary, historyErr := s.receiptList()
	frame := ReceiptWatchFrame{Operations: make([]WatchedOperation, 0, len(all)), HistoryComplete: historyErr == nil}
	for _, view := range all {
		op := WatchedOperation{Receipt: view.Receipt, Source: view.Source, Historical: view.Historical, NotStored: view.NotStored}
		if p.Admin() && !view.NotStored {
			op.Explanation = strings.TrimSpace(s.explainOutcome(view.Receipt))
		}
		frame.Operations = append(frame.Operations, op)
	}
	if p.Admin() {
		frame.Note = strings.TrimSpace(summary)
	}
	return frame
}

// watchReceipts writes the current frame, then a new one after each change,
// until the client leaves or the controller stops. The frame and its change
// signal are taken under one lock and written outside it, so a change during
// a write wakes the next frame; changes during a write are coalesced into it,
// and a frame equal to the last one written is not repeated. It has no timer.
func (s *Server) watchReceipts(ctx context.Context, leave context.CancelFunc, wire *Wire, p Principal) {
	// The client sends nothing after this request (methodHasInput): a frame
	// or EOF here is the client leaving.
	go func() {
		_, _ = wire.Read()
		leave()
	}()
	var last []byte
	for {
		s.mu.Lock()
		frame := s.watchFrame(p)
		changed := s.receiptsChanged()
		s.mu.Unlock()
		raw, err := json.Marshal(frame)
		if err != nil {
			_ = wire.Write(Frame{Type: "exit", Status: 2, Error: "operation list cannot be encoded"})
			return
		}
		if !bytes.Equal(raw, last) {
			if wire.Write(Frame{Type: "stdout", Data: append(raw, '\n')}) != nil {
				return
			}
			last = raw
		}
		select {
		case <-ctx.Done():
			return
		case <-changed:
		}
	}
}
