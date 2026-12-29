package mrdesc

import (
	"strings"
	"testing"
)

const sampleTableBefore = `OBJECT Table 36 Sales Header
{
  OBJECT-PROPERTIES
  {
    Date=01.01.26;
    Time=12:00:00;
    Version List=NAVW110.00;
  }
  PROPERTIES
  {
  }
  FIELDS
  {
    { 1   ;   ;Document Type       ;Option        ;OptionString=Quote,Order }
    { 2   ;   ;Sell-to Customer No.;Code20        ;OnValidate=BEGIN
                                                                MESSAGE('Old');
                                                              END;
                                                               }
  }
  KEYS
  {
    {    ;Document Type                           ;Clustered=Yes }
  }
  FIELDGROUPS
  {
  }
  CODE
  {

    PROCEDURE CheckCreditLimit@1(CustomerNo@1000 : Code[20]);
    BEGIN
      EXIT;
    END;

    BEGIN
    END.
  }
}
`

const sampleTableAfter = `OBJECT Table 36 Sales Header
{
  OBJECT-PROPERTIES
  {
    Date=02.01.26;
    Time=12:00:00;
    Version List=NAVW110.00;
  }
  PROPERTIES
  {
  }
  FIELDS
  {
    { 1   ;   ;Document Type       ;Option        ;OptionString=Quote,Order }
    { 2   ;   ;Sell-to Customer No.;Code20        ;OnValidate=BEGIN
                                                                MESSAGE('New');
                                                              END;
                                                               }
    { 50100;  ;Skip Credit Check   ;Boolean        }
  }
  KEYS
  {
    {    ;Document Type                           ;Clustered=Yes }
    {    ;Document Type,Skip Credit Check          }
  }
  FIELDGROUPS
  {
  }
  CODE
  {

    PROCEDURE CheckCreditLimit@1(CustomerNo@1000 : Code[20];Silent@1001 : Boolean);
    BEGIN
      IF NOT Silent THEN
        EXIT;
    END;

    BEGIN
    END.
  }
}
`

const sampleNewCodeunit = `OBJECT Codeunit 50020 Sales Credit Check Mgt.
{
  OBJECT-PROPERTIES
  {
    Date=02.01.26;
    Time=12:00:00;
  }
  PROPERTIES
  {
  }
  CODE
  {
    VAR
      CreditErr@1000 : TextConst 'ENU=Credit limit exceeded;RUS=Превышен кредитный лимит';

    PROCEDURE ValidateOrder@1(SalesHeader@1000 : Record 36);
    BEGIN
    END;

    LOCAL PROCEDURE CalcExposure@2(CustomerNo@1000 : Code[20]) : Decimal;
    BEGIN
      EXIT(0);
    END;

    [Integration]
    PROCEDURE OnBeforeCheckCreditLimit@3(VAR SalesHeader@1000 : Record 36;VAR IsHandled@1001 : Boolean);
    BEGIN
    END;

    [EventSubscriber(Codeunit,80,OnBeforePostSalesDoc,'',false,false)]
    LOCAL PROCEDURE HandleOnBeforePostSalesDoc@4(VAR SalesHeader@1000 : Record 36);
    BEGIN
    END;

    BEGIN
    END.
  }
}
`

func TestBuildAndRenderVariantAWithPublicInterface(t *testing.T) {
	summary := Build([]ChangeEntry{
		{
			Status:  StatusModified,
			OldPath: "objects/t36 - Sales Header.txt",
			NewPath: "objects/t36 - Sales Header.txt",
			Before:  []byte(sampleTableBefore),
			After:   []byte(sampleTableAfter),
		},
		{
			Status:  StatusAdded,
			NewPath: "objects/c50020 - Sales Credit Check Mgt..txt",
			After:   []byte(sampleNewCodeunit),
		},
		{
			Status:  StatusModified,
			OldPath: ".prereviewcal.json",
			NewPath: ".prereviewcal.json",
		},
	})

	if len(summary.Objects) != 2 {
		t.Fatalf("expected 2 C/AL objects, got %d", len(summary.Objects))
	}
	if len(summary.OtherFiles) != 1 {
		t.Fatalf("expected 1 other file, got %d", len(summary.OtherFiles))
	}

	mdRU := RenderMarkdown(summary, "rus")
	for _, want := range []string{
		"## Затронутые объекты (2)",
		"### Table 36 `Sales Header` _(изменён)_",
		"50100 \"Skip Credit Check\"",
		"_(публичный интерфейс)_",
		"`OnValidate`",
		"`\"Document Type\",\"Skip Credit Check\"`",
		"`CheckCreditLimit` _(изменена публичная сигнатура)_",
		"### Codeunit 50020 `Sales Credit Check Mgt.` _(новый)_",
		"`ValidateOrder` _(публичный интерфейс)_",
		"`LOCAL CalcExposure`",
		"`[IntegrationEvent] OnBeforeCheckCreditLimit` _(публичный интерфейс)_",
		"`[EventSubscriber] HandleOnBeforePostSalesDoc` (Codeunit 80)",
		"`TextConst CreditErr`",
		"### Прочие файлы (1)",
		"- `.prereviewcal.json` _(изменён)_",
	} {
		if !strings.Contains(mdRU, want) {
			t.Errorf("RU markdown missing %q\n--- got ---\n%s", want, mdRU)
		}
	}

	mdEN := RenderMarkdown(summary, "enu")
	for _, want := range []string{
		"## Affected objects (2)",
		"_(public interface)_",
		"_(public signature changed)_",
		"### Other files (1)",
	} {
		if !strings.Contains(mdEN, want) {
			t.Errorf("EN markdown missing %q\n--- got ---\n%s", want, mdEN)
		}
	}
}
