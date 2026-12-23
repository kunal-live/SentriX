package notifications

var notificationJobTransitions = map[string]map[string]bool{
	"PENDING":  {"SENT": true, "RETRYING": true, "FAILED": true},
	"RETRYING": {"SENT": true, "RETRYING": true, "FAILED": true},
	"SENT":     {},
	"FAILED":   {},
}

func canTransitionNotificationJob(from, to string) bool {
	return notificationJobTransitions[from][to]
}
