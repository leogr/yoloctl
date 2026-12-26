package agentbox

import (
	"testing"

	"github.com/leogr/yoloctl/internal/testhome"
	"github.com/leogr/yoloctl/internal/vmapi"
)

func TestMain(m *testing.M) {
	// A share lies at its own path here, except where a test puts it elsewhere.
	vmapi.SharePlace = func(share string) string { return share }
	testhome.Run(m)
}
