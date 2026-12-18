package main

const aircDeliveryWakeEnv = "AIRC_DELIVERY_WAKE"

func chatWakeForRole(role string) string {
	switch role {
	case "manager", "coordinator":
		return "messages"
	default:
		return "mentions"
	}
}
