package features

import (
	_ "embed"
	"fmt"
	"strings"

	"github.com/leogr/yoloctl/internal/managedchat"

	"github.com/leogr/yoloctl/internal/boxcache"
)

const openCodeDeliveryDir = "/usr/local/share/yoloctl/opencode-chat-delivery"

// OpenCodeDeliveryChoiceDir holds the OpenCode listener choice on the box's
// own cache mount, so it survives restart and recreate but not a copy.
const OpenCodeDeliveryChoiceDir = boxcache.Target + "/yoloctl"

// OpenCodeDeliveryServer is the URI of the chat-installed plugin folder. Its
// server part is server.js.
const OpenCodeDeliveryServer = "file://" + openCodeDeliveryDir

//go:embed opencode-delivery-server.mjs
var openCodeDeliveryServer []byte

//go:embed opencode-delivery-tui.mjs
var openCodeDeliveryTUI []byte

//go:embed opencode-delivery-contract.mjs
var openCodeDeliveryContract []byte

//go:embed opencode-delivery-sink.mjs
var openCodeDeliverySink []byte

//go:embed opencode-delivery.md
var openCodeDeliveryRecipe []byte

func openCodeDeliveryInstallDockerfile() string {
	return openCodeDeliveryRecipeFor(openCodeDeliveryServer)
}

func openCodeDeliveryRecipeFor(server []byte) string {
	var recipe strings.Builder
	fmt.Fprintf(&recipe, "RUN <<'OPENCODE_DELIVERY'\n#!/bin/sh\nset -eu\ninstall -d -m 0755 %s\n", openCodeDeliveryDir)
	for _, file := range []struct {
		name string
		data []byte
	}{
		{"server.js", []byte(strings.NewReplacer(
			`"@managed-airc-state-dir@"`, `"`+ManagedAIRCStateDir+`"`,
			`"@legacy-airc-state-dir@"`, `"`+managedchat.LegacyClientState+`"`,
			`"@legacy-airc-member-config@"`, `"`+managedchat.IdentityMount+"/"+managedchat.ClientConfigFile+`"`,
			`"@box-cache-dir@"`, `"`+OpenCodeDeliveryChoiceDir+`"`,
		).Replace(string(server)))},
		{"tui.js", openCodeDeliveryTUI},
		{"contract.js", openCodeDeliveryContract},
		{"sink.mjs", openCodeDeliverySink},
		{"README.md", openCodeDeliveryRecipe},
	} {
		fmt.Fprintf(&recipe, "base64 -d > %s/%s <<'OPENCODE_FILE'\n%sOPENCODE_FILE\nchmod 0444 %s/%s\n",
			openCodeDeliveryDir, file.name, aircBase64Lines(file.data), openCodeDeliveryDir, file.name)
	}
	recipe.WriteString("OPENCODE_DELIVERY")
	return recipe.String()
}
