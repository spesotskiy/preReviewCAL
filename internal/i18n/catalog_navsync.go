package i18n

// Stable machine-readable NAV Sync result codes (docs/NAV_SYNC_PLAN.md
// section 5.3). Callers switch on these codes; NavSyncMessage only provides
// the localized human-readable text for each code.
const (
	MsgNavSyncSaveBlocked       = "msg.navsync.save_blocked"
	NavSyncCodePlanStale        = "PLAN_STALE"
	NavSyncCodeDBBusy           = "DB_BUSY"
	NavSyncCodeObjectLocked     = "OBJECT_LOCKED"
	NavSyncCodeUnsavedDocument  = "UNSAVED_DOCUMENT"
	NavSyncCodeConflict         = "CONFLICT"
	NavSyncCodeNoBaseObject     = "NO_BASE_OBJECT"
	NavSyncCodeImportFailed     = "IMPORT_FAILED"
	NavSyncCodeCompileFailed    = "COMPILE_FAILED"
	NavSyncCodeSchemaSyncFailed = "SCHEMA_SYNC_FAILED"
	NavSyncCodeAccessDenied     = "ACCESS_DENIED"
	NavSyncCodeApprovalRequired = "APPROVAL_REQUIRED"
	NavSyncCodeInvalidRequest   = "INVALID_REQUEST"
	NavSyncCodeDBUnavailable    = "DB_UNAVAILABLE"
	NavSyncCodeExportFailed     = "EXPORT_FAILED"
	NavSyncCodeVerifyFailed     = "VERIFY_FAILED"
	NavSyncCodeNotFound         = "NOT_FOUND"
	NavSyncCodeUnknownHistory   = "UNKNOWN_HISTORY"
	NavSyncCodeFileChanged      = "FILE_CHANGED"
	NavSyncCodeDBChanged        = "DB_CHANGED"
	NavSyncCodeMatch            = "MATCH"
	NavSyncCodeNewObject        = "NEW_OBJECT"
	NavSyncCodeDeleted          = "DELETED"
	NavSyncCodeUncompiled       = "UNCOMPILED"
	NavSyncCodeCancelled        = "CANCELLED"
	NavSyncCodePartial          = "PARTIAL"
	NavSyncCodeInvalidConfig    = "INVALID_CONFIG"
	NavSyncCodeInvalidGit       = "INVALID_GIT"
	NavSyncCodeStorageError     = "STORAGE_ERROR"
	NavSyncCodeUnknown          = "UNKNOWN"
	NavSyncCodeNeedsReview      = "NEEDS_REVIEW"
	NavSyncCodeBaseRef          = "BASE_REF_UNAVAILABLE"
)

// Catalog keys for the NAV Sync messages above.
const (
	MsgNavSyncPlanStale        = "msg.navsync.plan_stale"
	MsgNavSyncDBBusy           = "msg.navsync.db_busy"
	MsgNavSyncObjectLocked     = "msg.navsync.object_locked"
	MsgNavSyncUnsavedDocument  = "msg.navsync.unsaved_document"
	MsgNavSyncConflict         = "msg.navsync.conflict"
	MsgNavSyncNoBaseObject     = "msg.navsync.no_base_object"
	MsgNavSyncImportFailed     = "msg.navsync.import_failed"
	MsgNavSyncCompileFailed    = "msg.navsync.compile_failed"
	MsgNavSyncSchemaSyncFailed = "msg.navsync.schema_sync_failed"
	MsgNavSyncAccessDenied     = "msg.navsync.access_denied"
	MsgNavSyncApprovalRequired = "msg.navsync.approval_required"
	MsgNavSyncInvalidRequest   = "msg.navsync.invalid_request"
	MsgNavSyncDBUnavailable    = "msg.navsync.db_unavailable"
	MsgNavSyncExportFailed     = "msg.navsync.export_failed"
	MsgNavSyncVerifyFailed     = "msg.navsync.verify_failed"
	MsgNavSyncNotFound         = "msg.navsync.not_found"
	MsgNavSyncUnknownHistory   = "msg.navsync.unknown_history"
	MsgNavSyncFileChanged      = "msg.navsync.file_changed"
	MsgNavSyncDBChanged        = "msg.navsync.db_changed"
	MsgNavSyncMatch            = "msg.navsync.match"
	MsgNavSyncNewObject        = "msg.navsync.new_object"
	MsgNavSyncDeleted          = "msg.navsync.deleted"
	MsgNavSyncUncompiled       = "msg.navsync.uncompiled"
	MsgNavSyncCancelled        = "msg.navsync.cancelled"
	MsgNavSyncPartial          = "msg.navsync.partial"
	MsgNavSyncInvalidConfig    = "msg.navsync.invalid_config"
	MsgNavSyncInvalidGit       = "msg.navsync.invalid_git"
	MsgNavSyncStorageError     = "msg.navsync.storage_error"
	MsgNavSyncUnknown          = "msg.navsync.unknown"
	MsgNavSyncNeedsReview      = "msg.navsync.needs_review"
	MsgNavSyncBaseRef          = "msg.navsync.base_ref_unavailable"
)

// navSyncCodeOrder lists every NAV Sync code in its stable contract order.
var navSyncCodeOrder = []string{
	NavSyncCodePlanStale,
	NavSyncCodeDBBusy,
	NavSyncCodeObjectLocked,
	NavSyncCodeUnsavedDocument,
	NavSyncCodeConflict,
	NavSyncCodeNoBaseObject,
	NavSyncCodeImportFailed,
	NavSyncCodeCompileFailed,
	NavSyncCodeSchemaSyncFailed,
	NavSyncCodeAccessDenied,
	NavSyncCodeApprovalRequired,
	NavSyncCodeInvalidRequest,
	NavSyncCodeDBUnavailable,
	NavSyncCodeExportFailed,
	NavSyncCodeVerifyFailed,
	NavSyncCodeNotFound,
	NavSyncCodeUnknownHistory,
	NavSyncCodeFileChanged,
	NavSyncCodeDBChanged,
	NavSyncCodeMatch,
	NavSyncCodeNewObject,
	NavSyncCodeDeleted,
	NavSyncCodeUncompiled,
	NavSyncCodeCancelled,
	NavSyncCodePartial,
	NavSyncCodeInvalidConfig,
	NavSyncCodeInvalidGit,
	NavSyncCodeStorageError,
	NavSyncCodeUnknown,
	NavSyncCodeNeedsReview,
	NavSyncCodeBaseRef,
}

// navSyncCodeToKey maps each stable NAV Sync code to its catalog key.
var navSyncCodeToKey = map[string]string{
	NavSyncCodePlanStale:        MsgNavSyncPlanStale,
	NavSyncCodeDBBusy:           MsgNavSyncDBBusy,
	NavSyncCodeObjectLocked:     MsgNavSyncObjectLocked,
	NavSyncCodeUnsavedDocument:  MsgNavSyncUnsavedDocument,
	NavSyncCodeConflict:         MsgNavSyncConflict,
	NavSyncCodeNoBaseObject:     MsgNavSyncNoBaseObject,
	NavSyncCodeImportFailed:     MsgNavSyncImportFailed,
	NavSyncCodeCompileFailed:    MsgNavSyncCompileFailed,
	NavSyncCodeSchemaSyncFailed: MsgNavSyncSchemaSyncFailed,
	NavSyncCodeAccessDenied:     MsgNavSyncAccessDenied,
	NavSyncCodeApprovalRequired: MsgNavSyncApprovalRequired,
	NavSyncCodeInvalidRequest:   MsgNavSyncInvalidRequest,
	NavSyncCodeDBUnavailable:    MsgNavSyncDBUnavailable,
	NavSyncCodeExportFailed:     MsgNavSyncExportFailed,
	NavSyncCodeVerifyFailed:     MsgNavSyncVerifyFailed,
	NavSyncCodeNotFound:         MsgNavSyncNotFound,
	NavSyncCodeUnknownHistory:   MsgNavSyncUnknownHistory,
	NavSyncCodeFileChanged:      MsgNavSyncFileChanged,
	NavSyncCodeDBChanged:        MsgNavSyncDBChanged,
	NavSyncCodeMatch:            MsgNavSyncMatch,
	NavSyncCodeNewObject:        MsgNavSyncNewObject,
	NavSyncCodeDeleted:          MsgNavSyncDeleted,
	NavSyncCodeUncompiled:       MsgNavSyncUncompiled,
	NavSyncCodeCancelled:        MsgNavSyncCancelled,
	NavSyncCodePartial:          MsgNavSyncPartial,
	NavSyncCodeInvalidConfig:    MsgNavSyncInvalidConfig,
	NavSyncCodeInvalidGit:       MsgNavSyncInvalidGit,
	NavSyncCodeStorageError:     MsgNavSyncStorageError,
	NavSyncCodeUnknown:          MsgNavSyncUnknown,
	NavSyncCodeNeedsReview:      MsgNavSyncNeedsReview,
	NavSyncCodeBaseRef:          MsgNavSyncBaseRef,
}

func init() {
	registerCatalog(map[string]Entry{
		MsgNavSyncSaveBlocked: {
			ENU: "NAV Sync paused automatic compilation. Check the database branch and deployment status before importing.",
			RUS: "NAV Sync приостановил автоматическую компиляцию. Перед импортом проверьте ветку и состояние БД.",
		},
		MsgNavSyncPlanStale: {
			ENU: "The plan is stale: the workspace, database, or configuration changed since it was built. Build a new plan.",
			RUS: "План устарел: рабочая папка, база данных или конфигурация изменились с момента его построения. Постройте новый план.",
		},
		MsgNavSyncDBBusy: {
			ENU: "Another NAV Sync operation is using this database. Wait for it to finish and try again.",
			RUS: "Другая операция NAV Sync использует эту базу данных. Дождитесь её завершения и повторите попытку.",
		},
		MsgNavSyncObjectLocked: {
			ENU: "The object is locked in C/SIDE. Unlock it, close the Object Designer, and try again.",
			RUS: "Объект заблокирован в C/SIDE. Снимите блокировку, закройте Object Designer и повторите попытку.",
		},
		MsgNavSyncUnsavedDocument: {
			ENU: "An affected document has unsaved changes. Save or discard them before continuing.",
			RUS: "За затронутым документом числятся несохранённые изменения. Сохраните или отмените их перед продолжением.",
		},
		MsgNavSyncConflict: {
			ENU: "The file and database versions differ and both sides changed. Resolve the conflict explicitly.",
			RUS: "Версии в файле и в базе данных различаются, и обе стороны изменились. Разрешите конфликт явно.",
		},
		MsgNavSyncNoBaseObject: {
			ENU: "The object does not exist in the base ref, so it cannot be restored from it.",
			RUS: "Объект отсутствует в базовой ссылке, поэтому его нельзя восстановить из неё.",
		},
		MsgNavSyncImportFailed: {
			ENU: "Import into the NAV database failed. See the finsql log for details.",
			RUS: "Импорт в базу данных NAV завершился с ошибкой. Подробности смотрите в журнале finsql.",
		},
		MsgNavSyncCompileFailed: {
			ENU: "Compilation failed. Fix the compilation errors and retry.",
			RUS: "Компиляция завершилась с ошибкой. Исправьте ошибки компиляции и повторите попытку.",
		},
		MsgNavSyncSchemaSyncFailed: {
			ENU: "Schema synchronization failed. Resolve the schema errors before continuing.",
			RUS: "Синхронизация схемы завершилась с ошибкой. Устраните ошибки схемы перед продолжением.",
		},
		MsgNavSyncAccessDenied: {
			ENU: "Access was denied for this operation or database.",
			RUS: "Доступ к этой операции или базе данных запрещён.",
		},
		MsgNavSyncApprovalRequired: {
			ENU: "This operation requires explicit approval before it can be applied.",
			RUS: "Эта операция требует явного подтверждения перед применением.",
		},
		MsgNavSyncInvalidRequest: {
			ENU: "The request is invalid or incomplete.",
			RUS: "Запрос недействителен или неполон.",
		},
		MsgNavSyncDBUnavailable: {
			ENU: "The NAV database is unavailable.",
			RUS: "База данных NAV недоступна.",
		},
		MsgNavSyncExportFailed: {
			ENU: "Export from the NAV database to files failed.",
			RUS: "Экспорт из базы данных NAV в файлы завершился с ошибкой.",
		},
		MsgNavSyncVerifyFailed: {
			ENU: "Verification of the result failed: the actual database state differs from the expected state.",
			RUS: "Проверка результата не пройдена: фактическое состояние базы данных отличается от ожидаемого.",
		},
		MsgNavSyncNotFound: {
			ENU: "The requested object or resource was not found.",
			RUS: "Запрошенный объект или ресурс не найден.",
		},
		MsgNavSyncUnknownHistory: {
			ENU: "The last confirmed synchronization state is unknown. Review the differences before writing.",
			RUS: "Последнее подтверждённое состояние синхронизации неизвестно. Проверьте различия перед записью.",
		},
		MsgNavSyncFileChanged: {
			ENU: "The file changed on disk since the plan was built.",
			RUS: "Файл на диске изменился с момента построения плана.",
		},
		MsgNavSyncDBChanged: {
			ENU: "The object changed in the database since the plan was built.",
			RUS: "Объект в базе данных изменился с момента построения плана.",
		},
		MsgNavSyncMatch: {
			ENU: "The file and database versions match.",
			RUS: "Версии в файле и в базе данных совпадают.",
		},
		MsgNavSyncNewObject: {
			ENU: "The object is new and does not exist in the other source yet.",
			RUS: "Объект новый и ещё отсутствует в другом источнике.",
		},
		MsgNavSyncDeleted: {
			ENU: "The object is deleted in one source but still exists in the other.",
			RUS: "Объект удалён в одном источнике, но ещё существует в другом.",
		},
		MsgNavSyncUncompiled: {
			ENU: "The object is not compiled.",
			RUS: "Объект не скомпилирован.",
		},
		MsgNavSyncCancelled: {
			ENU: "The operation was cancelled before completion.",
			RUS: "Операция отменена до завершения.",
		},
		MsgNavSyncPartial: {
			ENU: "The operation completed only partially. Review the per-object results.",
			RUS: "Операция выполнена лишь частично. Проверьте результаты по каждому объекту.",
		},
		MsgNavSyncInvalidConfig: {
			ENU: "The NAV Sync configuration is invalid.",
			RUS: "Конфигурация NAV Sync недействительна.",
		},
		MsgNavSyncInvalidGit: {
			ENU: "The Git repository state is invalid or unavailable for this operation.",
			RUS: "Состояние репозитория Git недействительно или недоступно для этой операции.",
		},
		MsgNavSyncStorageError: {
			ENU: "Local NAV Sync storage could not be read or written.",
			RUS: "Не удалось прочитать или записать локальное хранилище NAV Sync.",
		},
		MsgNavSyncUnknown: {
			ENU: "An unknown NAV Sync error occurred.",
			RUS: "Произошла неизвестная ошибка NAV Sync.",
		},
		MsgNavSyncBaseRef: {
			ENU: "Cannot resolve the Git base branch. Use Select Base Branch in VS Code or check navSync.baseRef in .prereviewcal.json.",
			RUS: "Не удалось определить базовую ветку Git. Выберите ветку через Select Base Branch в VS Code или проверьте navSync.baseRef в .prereviewcal.json.",
		},
		MsgNavSyncNeedsReview: {
			ENU: "The result needs manual review before continuing.",
			RUS: "Результат требует ручной проверки перед продолжением.",
		},
	})
}
