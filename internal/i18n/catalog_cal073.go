package i18n

// Catalog keys for CAL073 (AL LC0071): resetting the VAR handled flag in an
// [EventSubscriber] procedure (check-only).
const (
	MsgCAL073IsHandledReset = "rule.cal073.ishandled-reset"
)

func init() {
	registerCatalog(map[string]Entry{
		MsgCAL073IsHandledReset: {
			ENU: "do not reset VAR handled parameter '%s' in event subscriber '%s' (LC0071)",
			RUS: "не сбрасывайте VAR параметр-флаг '%s' в подписчике событий '%s' (LC0071)",
		},
	})
}
