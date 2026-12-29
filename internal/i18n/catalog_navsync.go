package i18n

import "strings"

// Stable machine-readable NAV Sync status / error codes.
const (
	NavSyncCodeInvalidRequest     = "INVALID_REQUEST"
	NavSyncCodeInvalidConfig      = "INVALID_CONFIG"
	NavSyncCodeSchemaSyncRequired = "SCHEMA_SYNC_REQUIRED"
	NavSyncCodeInvalidGit      = "INVALID_GIT"
	NavSyncCodeBaseRef         = "BASE_REF_UNAVAILABLE"
	NavSyncCodeAccessDenied    = "ACCESS_DENIED"
	NavSyncCodeDBUnavailable   = "DB_UNAVAILABLE"
	NavSyncCodeDBBusy          = "DB_BUSY"
	NavSyncCodeNotFound        = "NOT_FOUND"
	NavSyncCodeCancelled       = "CANCELLED"
	NavSyncCodeObjectLocked    = "OBJECT_LOCKED"
	NavSyncCodeDBModified      = "DB_MODIFIED"
	NavSyncCodeNoBaseObject    = "NO_BASE_OBJECT"
	NavSyncCodeDeleted         = "DELETED"
	NavSyncCodeUnsavedDocument = "UNSAVED_DOCUMENT"
	NavSyncCodeNewObject       = "NEW_OBJECT"
	NavSyncCodeUncompiled      = "UNCOMPILED"
	NavSyncCodeImportFailed    = "IMPORT_FAILED"
	NavSyncCodeCompileFailed   = "COMPILE_FAILED"
	NavSyncCodeExportFailed    = "EXPORT_FAILED"
	NavSyncCodeUnknown         = "UNKNOWN"
)

const navSyncMsgPrefix = "navsync.code."

// NavSyncMessage returns the localized message for a NAV Sync code in lang.
func NavSyncMessage(lang, code string) string {
	norm := strings.ToUpper(strings.TrimSpace(code))
	key := navSyncMsgPrefix + norm
	if _, ok := Lookup(key); ok {
		return Format(lang, key)
	}
	return Format(lang, navSyncMsgPrefix+NavSyncCodeUnknown)
}

func init() {
	registerCatalog(map[string]Entry{
		"navsync.check.summary": {
			ENU: "Changed objects: %d. Changed members: %d. Dependents: %d. Objects checked: %d. Diagnostics: %d. Errors: %d.",
			RUS: "Изменено объектов: %d. Изменено элементов: %d. Зависимых объектов: %d. Проверено объектов: %d. Сообщений: %d. Ошибок: %d.",
		},
		"navsync.check.empty": {
			ENU: "No changed objects to check.",
			RUS: "Нет изменённых объектов для проверки.",
		},
		"navsync.check.failed": {
			ENU: "Could not read or analyze %s.",
			RUS: "Не удалось прочитать или проверить объект %s.",
		},
		"navsync.check.stale": {
			ENU: "The workspace changed during analysis. Check changes again.",
			RUS: "Во время проверки изменились файлы проекта. Запустите проверку ещё раз.",
		},
		"finsql.connectionRequired": {
			ENU: "Set finsql.servername and finsql.database in .prereviewcal.local.json before running finsql.",
			RUS: "Перед запуском finsql укажите finsql.servername и finsql.database в .prereviewcal.local.json.",
		},
		navSyncMsgPrefix + NavSyncCodeInvalidRequest: {
			ENU: "Invalid NAV Sync request parameters.",
			RUS: "Некорректные параметры запроса NAV Sync.",
		},
		navSyncMsgPrefix + NavSyncCodeInvalidConfig: {
			ENU: "Invalid NAV Sync or finsql configuration. Check the connection in .prereviewcal.local.json.",
			RUS: "Некорректная конфигурация NAV Sync или finsql. Проверьте подключение в .prereviewcal.local.json.",
		},
		navSyncMsgPrefix + NavSyncCodeSchemaSyncRequired: {
			ENU: "Importing, restoring, or compiling Table objects requires finsql.synchronizeschemachanges = \"yes\" in .prereviewcal.local.json.",
			RUS: "Для импорта, восстановления и компиляции таблиц (Table) укажите finsql.synchronizeschemachanges = \"yes\" в .prereviewcal.local.json.",
		},
		navSyncMsgPrefix + NavSyncCodeInvalidGit: {
			ENU: "Workspace is not a valid Git repository.",
			RUS: "Рабочая папка не является корректным репозиторием Git.",
		},
		navSyncMsgPrefix + NavSyncCodeBaseRef: {
			ENU: "Base branch is unavailable. Select another base branch.",
			RUS: "Базовая ветка недоступна. Выберите другую базовую ветку.",
		},
		navSyncMsgPrefix + NavSyncCodeAccessDenied: {
			ENU: "Path is outside the workspace or not allowed.",
			RUS: "Путь находится вне рабочей папки или запрещён.",
		},
		navSyncMsgPrefix + NavSyncCodeDBUnavailable: {
			ENU: "NAV database is unavailable.",
			RUS: "База данных NAV недоступна.",
		},
		navSyncMsgPrefix + NavSyncCodeDBBusy: {
			ENU: "NAV database is busy with another PreReviewCAL operation.",
			RUS: "База данных NAV занята другой операцией PreReviewCAL.",
		},
		navSyncMsgPrefix + NavSyncCodeNotFound: {
			ENU: "NAV object was not found.",
			RUS: "Объект NAV не найден.",
		},
		navSyncMsgPrefix + NavSyncCodeCancelled: {
			ENU: "NAV Sync operation was cancelled.",
			RUS: "Операция NAV Sync отменена.",
		},
		navSyncMsgPrefix + NavSyncCodeObjectLocked: {
			ENU: "Object is locked in NAV.",
			RUS: "Объект заблокирован в NAV.",
		},
		navSyncMsgPrefix + NavSyncCodeDBModified: {
			ENU: "Object has Modified=Yes in NAV.",
			RUS: "У объекта в NAV установлен флаг Modified=Yes.",
		},
		navSyncMsgPrefix + NavSyncCodeNoBaseObject: {
			ENU: "Object does not exist in the base branch.",
			RUS: "Объект отсутствует в базовой ветке.",
		},
		navSyncMsgPrefix + NavSyncCodeDeleted: {
			ENU: "Object file was deleted from the worktree.",
			RUS: "Файл объекта удалён из рабочей папки.",
		},
		navSyncMsgPrefix + NavSyncCodeUnsavedDocument: {
			ENU: "Document has unsaved changes in the editor.",
			RUS: "У документа есть несохранённые изменения в редакторе.",
		},
		navSyncMsgPrefix + NavSyncCodeNewObject: {
			ENU: "New object (absent on the target side).",
			RUS: "Новый объект (отсутствует на целевой стороне).",
		},
		navSyncMsgPrefix + NavSyncCodeUncompiled: {
			ENU: "Object is not compiled in NAV.",
			RUS: "Объект не скомпилирован в NAV.",
		},
		navSyncMsgPrefix + NavSyncCodeImportFailed: {
			ENU: "Failed to import object into NAV.",
			RUS: "Не удалось импортировать объект в NAV.",
		},
		navSyncMsgPrefix + NavSyncCodeCompileFailed: {
			ENU: "Failed to compile object in NAV.",
			RUS: "Не удалось скомпилировать объект в NAV.",
		},
		navSyncMsgPrefix + NavSyncCodeExportFailed: {
			ENU: "Failed to export object from NAV.",
			RUS: "Не удалось экспортировать объект из NAV.",
		},
		navSyncMsgPrefix + NavSyncCodeUnknown: {
			ENU: "Unknown NAV Sync error.",
			RUS: "Неизвестная ошибка NAV Sync.",
		},
	})
}
