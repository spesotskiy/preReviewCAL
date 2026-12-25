package i18n

// Catalog keys for CAL072 (AL LC0065): an [EventSubscriber] declaration that
// does not match the publisher it binds to (check-only).
const (
	MsgCAL072PublisherNotFound      = "rule.cal072.publisher-not-found"
	MsgCAL072TriggerElementNotFound = "rule.cal072.trigger-element-not-found"
	MsgCAL072ParamNotFound          = "rule.cal072.param-not-found"
	MsgCAL072VarMismatch            = "rule.cal072.var-mismatch"
	MsgCAL072ParamTypeMismatch      = "rule.cal072.param-type-mismatch"
)

func init() {
	registerCatalog(map[string]Entry{
		MsgCAL072PublisherNotFound: {
			ENU: "event publisher '%s' was not found in %s %d (%s)",
			RUS: "издатель события '%s' не найден в объекте %s %d (%s)",
		},
		MsgCAL072TriggerElementNotFound: {
			ENU: "trigger event element '%s' was not found in %s %d (%s)",
			RUS: "элемент триггерного события '%s' не найден в объекте %s %d (%s)",
		},
		MsgCAL072ParamNotFound: {
			ENU: "subscriber parameter '%s' does not match any parameter of publisher '%s'",
			RUS: "параметр подписчика '%s' не соответствует ни одному параметру издателя '%s'",
		},
		MsgCAL072VarMismatch: {
			ENU: "parameter '%s' of subscriber '%s' has mismatched VAR modifier compared to publisher '%s'",
			RUS: "параметр '%s' подписчика '%s' отличается модификатором VAR от издателя '%s'",
		},
		MsgCAL072ParamTypeMismatch: {
			ENU: "parameter '%s' of subscriber '%s' has type %s incompatible with publisher parameter type %s",
			RUS: "параметр '%s' подписчика '%s' имеет тип %s, несовместимый с типом параметра издателя %s",
		},
	})
}
