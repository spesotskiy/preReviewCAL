# C/AL (NAV 2017) для Zed

Языковое расширение C/AL для [Zed](https://zed.dev) на базе грамматики [`editors/tree-sitter-cal`](../tree-sitter-cal) (E5.1).

Этап **E6.1**: только языковые возможности, без LSP. LSP-адаптер, диагностика, автодополнение и переход к определению относятся к **E6.2**.

## Что работает (E6.1)

- **Автоопределение языка**: файлы с расширением `.cal` и файлы, у которых первая строка `OBJECT <Type> <id> ...` (Table, Form, Report, Dataport, Codeunit, XMLport, MenuSuite, Page, Query).
- **Подсветка синтаксиса**: комментарии, строки, ключевые слова, типы, вызовы, встроенные функции и методы, свойства, переменные и параметры.
- **Outline**: объект, секции (`PROPERTIES`, `FIELDS`, `CONTROLS` и т.д.), триггеры, процедуры.
- **Сворачивание** (folds): объект, секции, процедуры, триггеры, блоки `BEGIN/END`, `CASE`, `REPEAT`.
- **Автоотступы** (indents): секции, `VAR`, `BEGIN ... END`, `CASE ... END`, `REPEAT ... UNTIL`.
- **Парные скобки и блоки** (brackets): `{}`, `[]`, `()`, `BEGIN/END`, `CASE/END`, `REPEAT/UNTIL`; автозакрытие `{}`, `[]`, `()`, `''`, `""`.
- **Text objects**: процедуры и триггеры (функции), объект (класс), комментарии.
- **Вложенный XML**: содержимое `RDLDATA` и `WORDLAYOUT` подсвечивается как XML (injections).

## Структура

```
editors/zed/
  extension.toml                 манифест; грамматика cal, rev зафиксирован
  languages/cal/config.toml      имя, суффиксы, first_line_pattern, комментарии, скобки
  languages/cal/*.scm            highlights, outline, brackets, indents, folds, textobjects, injections
  scripts/install-dev.ps1        dev-копия для локальной установки (Windows PowerShell 5.1 / PowerShell 7+)
  scripts/validate-queries.mjs   проверка конфигов и всех запросов против грамматики
```

## Требования

- Zed с поддержкой dev extensions.
- Windows 10/11, Windows PowerShell 5.1 или PowerShell 7+.
- Git в `PATH`.
- Для `validate-queries.mjs`: Node.js 18+ и однократный `npm ci` в `editors/tree-sitter-cal` (ставит tree-sitter CLI 0.25.10 в `node_modules`, каталог игнорируется git).

## Установка как dev extension на Windows

### Вариант 1: скрипт (рекомендуется)

Нужен, потому что в `extension.toml` грамматика привязана к коммиту `rev`, а свежие изменения грамматики ещё не запушены. Скрипт не меняет tracked-файлы: он копирует `extension.toml` и `languages/` во временную папку и подставляет `repository = "file:///<этот репозиторий>"` и `rev = <HEAD>`.

1. Из корня репозитория:

   ```powershell
   powershell -ExecutionPolicy Bypass -File editors\zed\scripts\install-dev.ps1
   ```

   По умолчанию папка создаётся в `%TEMP%\prereviewcal-zed-dev`. Другой путь: `-OutDir C:\zed\cal-dev`. Существующая папка заменяется только если в ней есть маркер `.prereviewcal-zed-dev` от этого скрипта.

2. В Zed откройте палитру команд (`ctrl-shift-p`) и выполните `zed: install dev extension`. Выберите папку, которую вывел скрипт.

Грамматика собирается из **закоммиченного** `HEAD`. После правок в `editors/tree-sitter-cal` сначала сделайте коммит, затем снова запустите скрипт и переустановите dev extension. Скрипт предупреждает, если в `editors/tree-sitter-cal` есть незакоммиченные изменения.

### Вариант 2: напрямую

1. `zed: install dev extension` → выберите папку `editors/zed` этого репозитория.
2. Zed возьмёт грамматику из `[grammars.cal]`: `repository = https://github.com/spesotskiy/preReviewCAL`, `rev = ce865eef7c14481ee795d2aed0aa689a40814058`. Этот коммит должен быть доступен на GitHub. Если его там ещё нет, используйте вариант 1.

## Автоопределение `.txt`

Экспорты NAV имеют расширение `.txt`, которое в Zed по умолчанию относится к Plain Text. Расширение **не** регистрирует `txt` в `path_suffixes` (чтобы не перехватывать обычные текстовые файлы). Вместо этого `first_line_pattern` проверяет первую строку файла: `OBJECT <Type> <id> ...`. Пустые файлы, `Hello world` и строки вроде `OBJECT Table abc Name` не распознаются.

Если Zed оставляет `.txt` как Plain Text, назначьте тип явно. Для папки с экспортами NAV создайте `.zed/settings.json` в проекте:

```json
{
  "file_types": {
    "C/AL": ["*.txt"]
  }
}
```

`*.txt` затронет все текстовые файлы в проекте, поэтому используйте такой параметр только в проектах с объектами NAV. Для одного файла: нижняя панель → `Select Language` → `C/AL`.

## Диагностика

- `zed: open log` (палитра команд): ошибки загрузки расширения, клонирования и сборки грамматики, компиляции запросов.
- Если языка нет в списке: проверьте в панели расширений, что `C/AL (NAV 2017)` установлен как dev extension и указывает на нужную папку.
- Подсветки RDLDATA нет: в Zed должен быть доступен язык `xml` (встроенный или из галереи расширений).

## Проверка без GUI

```powershell
node editors/zed/scripts/validate-queries.mjs
```

Скрипт проверяет:

- `extension.toml`: схема, `rev` (40-символьный SHA, существует в git, совпадает с рабочим деревом), `path` с `src/parser.c`.
- `config.toml`: суффиксы без `txt`, `first_line_pattern` (9 типов объектов, негативные строки, все `.txt` из `testdata/`, совпадение с `objectHeaderRe` из `internal/objectfile/parser.go`).
- Все 7 `.scm` компилируются через `tree-sitter query` и дают ожидаемые захваты на реальных объектах из `testdata/` и на синтетическом отчёте с `RDLDATA` (и без него).

## Известные ограничения E6.1

- **Ручная проверка в GUI Zed на Windows** в этом этапе не выполнена. Проверены конфиги, запросы и сборка dev-копии; поведение в редакторе нужно проверить вручную.
- Автоотступы не охватывают `IF ... THEN` без `BEGIN` (однострочное тело без отступа).
- Outline для строк `FIELDS`/`KEYS`/`CONTROLS` берёт первое значение строки, а не имя элемента; для полей это обычно номер поля.
- `not_in` в `brackets` работает по областям (`string`, `comment`), которые задаются в `overrides.scm`. Этот файл в E6.1 не добавлен, поэтому автозакрытие кавычек внутри строк и комментариев не отключается.
- Нет LSP, диагностики, автодополнения и навигации: это E6.2.
