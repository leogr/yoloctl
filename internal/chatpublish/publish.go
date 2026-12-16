// Package chatpublish sends local SYSTEM records to a managed AIRC server.
package chatpublish

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"time"

	"github.com/leogr/yoloctl/internal/managedchat"
)

const (
	SystemLocalFeature              = "system-local"
	SystemLocalJoinedAccountFeature = "system-local-joined-account"
)

// SystemPost is the envelope for a controller-authored AIRC SYSTEM record.
type SystemPost struct {
	Kind     string         `json:"kind"`
	Severity string         `json:"severity"`
	Text     string         `json:"text"`
	Data     map[string]any `json:"data,omitempty"`
	To       SystemTarget   `json:"to"`
}

// SystemTarget selects all active channels, configured account membership,
// or one account's live joins. AIRC resolves the destinations and handles fan-out.
type SystemTarget struct {
	All           bool     `json:"all,omitempty"`
	Accounts      []string `json:"accounts,omitempty"`
	JoinedAccount string   `json:"joined_account,omitempty"`
}

func (t SystemTarget) Empty() bool {
	return t.selectorCount() == 0
}

func (t SystemTarget) selectorCount() int {
	count := 0
	for _, present := range []bool{t.All, len(t.Accounts) != 0, t.JoinedAccount != ""} {
		if present {
			count++
		}
	}
	return count
}

type SystemReceipt struct {
	Time    time.Time      `json:"time"`
	Records []SystemRecord `json:"records"`
}

type SystemRecord struct {
	Channel string `json:"channel"`
	MsgID   string `json:"msgid"`
}

// SystemPublishRefusal is an explicit reply that confirms AIRC stored nothing.
type SystemPublishRefusal struct{ Code string }

func (r *SystemPublishRefusal) Error() string { return "AIRC refused SYSTEM publish: " + r.Code }

var ErrSystemPublishUncertain = errors.New("AIRC SYSTEM publish outcome is uncertain")

// ErrNoJoinedChannels confirms that the selected account had no destinations.
var ErrNoJoinedChannels = errors.New("AIRC SYSTEM publish found no joined channels")

// SystemPublish makes one verified exchange. An uncertain reply may follow a
// committed post and must never be resent.
func SystemPublish(ctx context.Context, c managedchat.Control, post SystemPost) (SystemReceipt, error) {
	if post.To.selectorCount() != 1 {
		return SystemReceipt{}, errors.New("SYSTEM publish requires exactly one target form")
	}
	request := struct {
		Op      string `json:"op"`
		Version int    `json:"version"`
		Source  string `json:"source"`
		SystemPost
	}{Op: "system_publish", Version: 1, Source: "yoloctl", SystemPost: post}
	wire, err := json.Marshal(request)
	if err != nil {
		return SystemReceipt{}, err
	}
	line, attempted, err := exchange(ctx, c, append(wire, '\n'))
	if err != nil {
		if attempted {
			err = fmt.Errorf("%w: %w", ErrSystemPublishUncertain, err)
		}
		return SystemReceipt{}, err
	}
	var reply struct {
		OK     *bool           `json:"ok"`
		Code   string          `json:"code"`
		Error  *string         `json:"error"`
		Result json.RawMessage `json:"result"`
	}
	if err := json.Unmarshal(line, &reply); err != nil || reply.OK == nil {
		return SystemReceipt{}, ErrSystemPublishUncertain
	}
	if !*reply.OK {
		if reply.Error != nil && reply.Result == nil {
			switch reply.Code {
			case "INVALID_REQUEST", "INVALID_TARGET", "RATE_LIMITED", "STORE_FAILED":
				return SystemReceipt{}, &SystemPublishRefusal{Code: reply.Code}
			case "NO_JOINED_CHANNELS":
				if post.To.JoinedAccount != "" {
					return SystemReceipt{}, ErrNoJoinedChannels
				}
			}
		}
		return SystemReceipt{}, ErrSystemPublishUncertain
	}
	var receipt SystemReceipt
	if reply.Code != "" || reply.Error != nil || json.Unmarshal(reply.Result, &receipt) != nil ||
		receipt.Time.IsZero() || len(receipt.Records) == 0 {
		return SystemReceipt{}, ErrSystemPublishUncertain
	}
	for _, record := range receipt.Records {
		if managedchat.ValidateChannelName(record.Channel) != nil || record.MsgID == "" {
			return SystemReceipt{}, ErrSystemPublishUncertain
		}
	}
	return receipt, nil
}

// Reuse the selected room's control socket and live verifier. Keep publish
// framing in the controller so changing it does not change the VM init.
func exchange(ctx context.Context, c managedchat.Control, wire []byte) ([]byte, bool, error) {
	if c.VerifyPeer == nil {
		return nil, false, errors.New("AIRC control requires live peer verification")
	}
	conn, err := (&net.Dialer{}).DialContext(ctx, "unix", c.Socket)
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = conn.Close() }()
	peer, ok := conn.(*net.UnixConn)
	if !ok {
		return nil, false, errors.New("AIRC control is not a private Unix connection")
	}
	if err := c.VerifyPeer(peer); err != nil {
		return nil, false, err
	}
	stop := context.AfterFunc(ctx, func() { _ = peer.Close() })
	defer stop()
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	if _, err := peer.Write(wire); err != nil {
		if ctx.Err() != nil {
			return nil, true, ctx.Err()
		}
		return nil, true, err
	}
	line, err := bufio.NewReaderSize(peer, managedchat.ControlResponseLimit+1).ReadSlice('\n')
	if ctx.Err() != nil {
		return nil, true, ctx.Err()
	}
	if err != nil || len(line) > managedchat.ControlResponseLimit {
		return nil, true, errors.New("invalid or incomplete bounded AIRC control reply")
	}
	return line, true, nil
}
