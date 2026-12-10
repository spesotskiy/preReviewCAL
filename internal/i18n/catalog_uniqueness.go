package i18n

// Catalog keys for internal/uniqueness CAL040 conflict messages. The ENU
// templates must stay byte-identical to the canonical English strings kept in
// Conflict.Message (existing tests compare them verbatim).
const (
	MsgCAL040ConflictClaimed  = "msg.cal040.conflict.claimed"
	MsgCAL040ConflictNoFreeID = "msg.cal040.conflict.no-free-id"
)

func init() {
	registerCatalog(map[string]Entry{
		MsgCAL040ConflictClaimed: {
			ENU: "duplicate %s ID %d at %s:%d — CONFLICT, resolve manually (ID also claimed by %s; existing objects are never auto-renumbered)",
			RUS: "дубликат %s ID %d в %s:%d — КОНФЛИКТ, разрешите вручную (ID также занят %s; существующие объекты не перенумеровываются автоматически)",
		},
		MsgCAL040ConflictNoFreeID: {
			ENU: "duplicate %s ID %d at %s:%d — CONFLICT, resolve manually (no free ID in configured range %d-%d)",
			RUS: "дубликат %s ID %d в %s:%d — КОНФЛИКТ, разрешите вручную (нет свободного ID в настроенном диапазоне %d-%d)",
		},
	})
}
