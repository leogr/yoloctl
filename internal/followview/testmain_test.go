package followview

import (
	"testing"

	"github.com/leogr/yoloctl/internal/vmapi"
)

// In these tests a share lies at its own path, as if this machine were the VM.
// TestGuestReadsAtTheSharesPlace has the two apart.
func TestMain(m *testing.M) {
	vmapi.SharePlace = func(share string) string { return share }
	m.Run()
}
