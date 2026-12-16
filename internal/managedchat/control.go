package managedchat

import (
	"bufio"
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"slices"
)

const ControlLimit = 16 << 10 // request and feature-probe limit
const ControlResponseLimit = 1 << 20

type Features struct {
	Protocol int      `json:"protocol"`
	Features []string `json:"features"`
}

// Has reports one optional feature of a supported protocol.
func (f Features) Has(name string) bool {
	return f.Protocol == 1 && slices.Contains(f.Features, name)
}

func (f Features) Require(names ...string) error {
	if f.Protocol != 1 {
		return errors.New("unsupported AIRC managed protocol; update the managed server image explicitly")
	}
	for _, name := range names {
		if !slices.Contains(f.Features, name) {
			return fmt.Errorf("packaged AIRC lacks %s; update its reviewed source/image before applying managed chat", name)
		}
	}
	return nil
}

type Applied struct {
	Features
	Schema             int                    `json:"schema,omitempty"`
	Incarnation        string                 `json:"incarnation"`
	Generation         uint64                 `json:"applied_generation"`
	ConfigSHA256       string                 `json:"config_sha256"`
	Listeners          Listeners              `json:"listeners"`
	Accounts           map[string]Connections `json:"accounts"`
	ConfiguredAccounts uint64                 `json:"configured_accounts"`
}
type Listeners struct {
	IRC       string `json:"irc"`
	Artifacts string `json:"artifacts"`
}
type Connections struct {
	Connections uint64 `json:"connections"`
}

func (a Applied) Validate() error {
	if err := a.Require("unix-listeners", "control-reload", "server-presence"); err != nil {
		return err
	}
	if a.Schema >= InviteAccessSchema || a.Has("invite-access") || a.Has("control-invite-access") {
		if err := a.RequireInviteAccess(); err != nil {
			return err
		}
	} else if err := a.Require("acl-revoke"); err != nil {
		return err
	}
	if len(a.Incarnation) < 16 || len(a.Incarnation) > 80 {
		return errors.New("missing bounded AIRC server incarnation")
	}
	for _, c := range a.Incarnation {
		if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9') && c != '-' {
			return errors.New("invalid AIRC server incarnation")
		}
	}
	digest, err := hex.DecodeString(a.ConfigSHA256)
	if err != nil || len(digest) != 32 || hex.EncodeToString(digest) != a.ConfigSHA256 {
		return errors.New("invalid AIRC applied configuration digest")
	}
	if a.Listeners.IRC != "unix" || a.Listeners.Artifacts != "unix" {
		return errors.New("managed AIRC listeners must both use Unix sockets")
	}
	return nil
}

func (a Applied) Matches(want Rendered) error {
	if err := a.Validate(); err != nil {
		return err
	}
	if a.Generation != want.Generation || a.ConfigSHA256 != want.ConfigSHA256 {
		return errors.New("managed chat desired generation/configuration is not applied")
	}
	if a.ConfiguredAccounts != uint64(len(want.Accounts)) {
		return errors.New("AIRC configured account inventory differs from desired membership")
	}
	for account, connections := range a.Accounts {
		if connections.Connections > 0 && !slices.Contains(want.Accounts, account) {
			return errors.New("revoked AIRC sessions remain connected")
		}
	}
	return nil
}

type Control struct {
	Socket string
	// VerifyPeer must bind the connection to the expected live container and
	// sandbox UID, not merely a socket path or the server's claimed identity.
	VerifyPeer func(*net.UnixConn) error
}

type controlRequest struct {
	Op      string              `json:"op"`
	Channel string              `json:"channel,omitempty"`
	ID      string              `json:"id,omitempty"`
	Action  ChannelAccessAction `json:"action,omitempty"`
	Account string              `json:"account,omitempty"`
}

// Call performs exactly one verified exchange under the caller context. A failed/lost reload is uncertain.
// This method never reconnects, resends, unlinks a socket or restarts a server.
func (c Control) Call(ctx context.Context, op string) (Applied, error) {
	var applied Applied
	if op != "status" && op != "reload" {
		return applied, errors.New("invalid AIRC control operation")
	}
	err := c.exchange(ctx, controlRequest{Op: op}, &applied)
	return applied, err
}

// ChannelStatus is the server's committed lifecycle observation. ID identifies
// an AIRC channel incarnation. Incarnation identifies the serving process.
type ChannelStatus struct {
	Channel     string          `json:"channel"`
	ID          string          `json:"id"`
	State       string          `json:"state"`
	Generation  uint64          `json:"applied_generation"`
	Digest      string          `json:"config_sha256"`
	Incarnation string          `json:"incarnation"`
	Mode        *ChannelMode    `json:"mode"`
	Grants      []ChannelGrant  `json:"grants"`
	Joined      []ChannelJoined `json:"joined"`
}

func (c Control) ChannelStatus(ctx context.Context, channel string, applied Applied) (ChannelStatus, error) {
	var status ChannelStatus
	if err := ValidateChannelName(channel); err != nil {
		return status, err
	}
	request := controlRequest{Op: "channel_status", Channel: channel}
	if applied.Schema == InviteAccessSchema {
		var wire struct {
			ChannelStatus
			ID   json.RawMessage `json:"id"`
			Mode json.RawMessage `json:"mode"`
		}
		if err := c.exchange(ctx, request, &wire); err != nil {
			return status, err
		}
		status = wire.ChannelStatus
		if len(wire.ID) == 0 || len(wire.Mode) == 0 ||
			json.Unmarshal(wire.ID, &status.ID) != nil || json.Unmarshal(wire.Mode, &status.Mode) != nil {
			return status, errors.New("invalid AIRC channel access observation")
		}
		if err := status.validateAccess(); err != nil {
			return status, err
		}
	} else if err := c.exchange(ctx, request, &status); err != nil {
		return status, err
	}
	if status.Channel != channel || !applied.matchesChannelProof(status.Generation, status.Digest, status.Incarnation) {
		return status, errors.New("AIRC channel observation does not match the verified applied configuration")
	}
	switch status.State {
	case "active", "archived", "purged":
		return status, ValidateAIRCChannelID(status.ID)
	case "absent":
		if status.ID == "" {
			return status, nil
		}
	}
	return status, errors.New("invalid AIRC channel lifecycle observation")
}

func (c Control) exchange(ctx context.Context, request controlRequest, result any) error {
	if c.VerifyPeer == nil {
		return errors.New("AIRC control requires live peer verification")
	}
	conn, err := (&net.Dialer{}).DialContext(ctx, "unix", c.Socket)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	u, ok := conn.(*net.UnixConn)
	if !ok {
		return errors.New("AIRC control is not a private Unix connection")
	}
	if err := c.VerifyPeer(u); err != nil {
		return err
	}
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := json.NewEncoder(conn).Encode(request); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return err
	}
	line, err := bufio.NewReaderSize(conn, ControlResponseLimit+1).ReadSlice('\n')
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil || len(line) > ControlResponseLimit {
		return errors.New("invalid or incomplete bounded AIRC control reply; inspect status before retrying")
	}
	var reply struct {
		OK     bool            `json:"ok"`
		Code   string          `json:"code"`
		Result json.RawMessage `json:"result"`
		Error  json.RawMessage `json:"error"`
	}
	if err := json.Unmarshal(bytes.TrimSpace(line), &reply); err != nil {
		return errors.New("invalid AIRC control JSON reply")
	}
	if !reply.OK {
		for _, code := range []string{"GENERATION_STALE", "GENERATION_CONFLICT", "RESTART_REQUIRED"} {
			if reply.Code == code {
				return fmt.Errorf("AIRC control rejected %s; inspect status before retrying", code)
			}
		}
		if request.Op == "channel_access" || request.Op == "channel_status" {
			var message string
			if json.Unmarshal(reply.Error, &message) == nil && message != "" && reply.Code != "" && len(reply.Result) == 0 {
				if request.Op == "channel_status" || definiteChannelRefusal(reply.Code) {
					return &ControlRefusal{Code: reply.Code, Message: message}
				}
				return fmt.Errorf("AIRC channel access %s: %s", reply.Code, message)
			}
		}
		return errors.New("AIRC control rejected the request; inspect status and server configuration")
	}
	if err := json.Unmarshal(reply.Result, result); err != nil {
		return errors.New("invalid AIRC control result")
	}
	return nil
}
