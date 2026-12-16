package managedchat

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
)

// InviteAccessSchema is the first AIRC database schema with managed access.
const InviteAccessSchema = 12

func (a Applied) RequireInviteAccess() error {
	if a.Schema != InviteAccessSchema {
		return errors.New("managed channel access requires AIRC schema 12; upgrade the space's matched AIRC distribution")
	}
	return a.Require("invite-access", "control-invite-access")
}

func (a Applied) matchesChannelProof(generation uint64, digest, incarnation string) bool {
	return generation == a.Generation && digest == a.ConfigSHA256 && incarnation == a.Incarnation
}

// ControlRefusal is the selected daemon's explicit rejection of a request.
type ControlRefusal struct {
	Code    string
	Message string
}

func (e *ControlRefusal) Error() string { return e.Message }

func definiteChannelRefusal(code string) bool {
	switch code {
	case "INVALID_REQUEST", "CHANNEL_UNAVAILABLE", "CHANNEL_REPLACED", "INVALID_ACCOUNT",
		"CHANNEL_OPEN", "PROTECTED_FOUNDER", "NO_ELIGIBLE_OPERATOR":
		return true
	}
	return false
}

type ChannelMode string

const (
	ChannelOpen   ChannelMode = "open"
	ChannelClosed ChannelMode = "closed"
)

func (m ChannelMode) valid() bool { return m == ChannelOpen || m == ChannelClosed }

type ChannelGrant struct {
	Account string `json:"account"`
	Pending *bool  `json:"pending"`
}

type ChannelJoined struct {
	Account  string `json:"account"`
	Sessions uint64 `json:"joined_sessions"`
}

func (s ChannelStatus) validateAccess() error {
	if s.Grants == nil || s.Joined == nil {
		return errors.New("AIRC channel observation is missing its grants or joined sessions")
	}
	if s.State == "active" {
		if s.Mode == nil || !s.Mode.valid() {
			return errors.New("AIRC active channel has an invalid access mode")
		}
	} else if s.Mode != nil || len(s.Grants) != 0 || len(s.Joined) != 0 {
		return errors.New("AIRC inactive channel reported access or joined sessions")
	}
	previous := ""
	for _, grant := range s.Grants {
		if grant.Pending == nil || !validControlAccount(grant.Account) || grant.Account <= previous {
			return errors.New("AIRC channel grants are invalid or out of order")
		}
		previous = grant.Account
	}
	previous = ""
	for _, joined := range s.Joined {
		if joined.Sessions == 0 || !validControlAccount(joined.Account) || joined.Account <= previous {
			return errors.New("AIRC joined accounts are invalid or out of order")
		}
		previous = joined.Account
	}
	return nil
}

func validControlAccount(account string) bool {
	return ValidateNickname(account) == nil && strings.ToLower(account) == account
}

type ChannelAccessAction string

const (
	ChannelInvite          ChannelAccessAction = "invite"
	ChannelRemove          ChannelAccessAction = "remove"
	ChannelOpenAccess      ChannelAccessAction = "open"
	ChannelCloseKeepJoined ChannelAccessAction = "close_keep_joined"
)

type ChannelAccessResult struct {
	Channel        string              `json:"channel"`
	ID             string              `json:"id"`
	Generation     uint64              `json:"applied_generation"`
	Digest         string              `json:"config_sha256"`
	Incarnation    string              `json:"incarnation"`
	Action         ChannelAccessAction `json:"action"`
	Mode           ChannelMode         `json:"mode"`
	Account        string              `json:"account,omitempty"`
	Granted        *bool               `json:"granted,omitempty"`
	Readable       *bool               `json:"readable,omitempty"`
	Pending        *bool               `json:"pending,omitempty"`
	JoinedSessions *uint64             `json:"joined_sessions,omitempty"`
	KickedSessions *uint64             `json:"kicked_sessions,omitempty"`
	NewlyRetained  []string            `json:"newly_retained,omitempty"`
}

// MarshalJSON retains the explicit empty decision for a close that grants
// access to no new accounts. Other actions omit that field.
func (r ChannelAccessResult) MarshalJSON() ([]byte, error) {
	type fields ChannelAccessResult
	var newlyRetained *[]string
	if r.NewlyRetained != nil {
		newlyRetained = &r.NewlyRetained
	}
	return json.Marshal(struct {
		fields
		NewlyRetained *[]string `json:"newly_retained,omitempty"`
	}{fields(r), newlyRetained})
}

// VerifyDecision validates the action-specific proof again at a JSON hop
// outside the private socket. It does not manufacture an applied status.
func (r ChannelAccessResult) VerifyDecision(name, id string, action ChannelAccessAction, account string, generation uint64) error {
	digest, err := hex.DecodeString(r.Digest)
	if ValidateChannelName(r.Channel) != nil || (name != "" && name != r.Channel) || ValidateAIRCChannelID(id) != nil ||
		r.ID != id || r.Action != action || r.Account != account || r.Generation != generation || generation == 0 ||
		!r.Mode.valid() || len(r.Incarnation) < 16 || len(r.Incarnation) > 80 || err != nil || len(digest) != 32 || hex.EncodeToString(digest) != r.Digest {
		return errors.New("channel access reply differs from the verified request")
	}
	return r.validateEffect()
}

// ChannelAccess sends one mutation bound to the previously reviewed lifecycle
// UUID. The applied proof constrains the response only. The actor evaluates
// the current access in its turn, including IRC changes since the review.
func (c Control) ChannelAccess(ctx context.Context, selected ChannelStatus, action ChannelAccessAction, account string, applied Applied) (ChannelAccessResult, error) {
	var result ChannelAccessResult
	if err := applied.RequireInviteAccess(); err != nil {
		return result, err
	}
	if selected.State != "active" || ValidateChannelName(selected.Channel) != nil || ValidateAIRCChannelID(selected.ID) != nil ||
		!applied.matchesChannelProof(selected.Generation, selected.Digest, selected.Incarnation) {
		return result, errors.New("channel access requires the reviewed active lifecycle and applied proof")
	}
	switch action {
	case ChannelInvite, ChannelRemove:
		if !validControlAccount(account) {
			return result, errors.New("channel access requires a canonical account")
		}
	case ChannelOpenAccess, ChannelCloseKeepJoined:
		if account != "" {
			return result, errors.New("changing channel mode omits the account")
		}
	default:
		return result, errors.New("invalid managed channel access action")
	}
	request := controlRequest{Op: "channel_access", Channel: selected.Channel, ID: selected.ID, Action: action, Account: account}
	if err := c.exchange(ctx, request, &result); err != nil {
		return result, err
	}
	if result.Channel != request.Channel || result.ID != request.ID || result.Action != action || result.Account != account ||
		!applied.matchesChannelProof(result.Generation, result.Digest, result.Incarnation) || !result.Mode.valid() {
		return result, errors.New("AIRC channel access reply differs from the verified request")
	}
	return result, result.validateEffect()
}

func (r ChannelAccessResult) validateEffect() error {
	accountProof := r.Granted != nil && r.Readable != nil && r.Pending != nil && r.JoinedSessions != nil && r.KickedSessions != nil
	accountFields := r.Granted != nil || r.Readable != nil || r.Pending != nil || r.JoinedSessions != nil || r.KickedSessions != nil
	switch r.Action {
	case ChannelInvite:
		if accountProof && *r.Granted && *r.Readable && *r.KickedSessions == 0 && r.NewlyRetained == nil {
			return nil
		}
	case ChannelRemove:
		if accountProof && r.Mode == ChannelClosed && !*r.Granted && !*r.Readable && !*r.Pending &&
			*r.JoinedSessions == 0 && r.NewlyRetained == nil {
			return nil
		}
	case ChannelOpenAccess:
		if !accountFields && r.Mode == ChannelOpen && r.NewlyRetained == nil {
			return nil
		}
	case ChannelCloseKeepJoined:
		if !accountFields && r.Mode == ChannelClosed && r.NewlyRetained != nil {
			previous := ""
			for _, account := range r.NewlyRetained {
				if !validControlAccount(account) || account <= previous {
					return errors.New("AIRC close reported invalid retained accounts")
				}
				previous = account
			}
			return nil
		}
	}
	return errors.New("AIRC channel access reply did not prove the requested effect")
}
