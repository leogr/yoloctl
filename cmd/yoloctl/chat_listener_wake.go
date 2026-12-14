package main

import "github.com/leogr/yoloctl/internal/boxrole"

const aircDeliveryWakeEnv = "AIRC_DELIVERY_WAKE"

func chatWakeForRole(role string) string {
	switch boxrole.Folder(role) {
	case boxrole.BuiltinRoot + "/manager", boxrole.BuiltinRoot + "/coordinator":
		return "messages"
	default:
		return "mentions"
	}
}
