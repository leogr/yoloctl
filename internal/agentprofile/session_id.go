package agentprofile

import "regexp"

const (
	SessionIDFormatUUID     = "uuid"
	SessionIDFormatOpenCode = "opencode_session"
)

var (
	sessionUUID       = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	openCodeSessionID = regexp.MustCompile(`^ses_[0-9a-f]{12}[0-9A-Za-z]{14}$`)
	openCodePromptID  = regexp.MustCompile(`^msg_[0-9a-f]{12}[0-9A-Za-z]{14}$`)
)

// RecordIDFormat keeps the original UUID record encoding.
func (s *SessionSpec) RecordIDFormat() string {
	if s == nil || s.IDFormat == SessionIDFormatUUID {
		return ""
	}
	return s.IDFormat
}

func ValidSessionID(format, id string) bool {
	switch format {
	case "", SessionIDFormatUUID:
		return sessionUUID.MatchString(id)
	case SessionIDFormatOpenCode:
		return openCodeSessionID.MatchString(id)
	}
	return false
}

func ValidPromptID(format, id string) bool {
	if format == SessionIDFormatOpenCode {
		return openCodePromptID.MatchString(id)
	}
	return ValidSessionID(format, id)
}
