package objectfile

import (
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"

	"prereviewcal/internal/cal"
)

const raceTableFixture = `OBJECT Table 50950 Race Ledger
{
  OBJECT-PROPERTIES
  {
    Date=26.12.26;
    Time=12:00:00;
    Modified=Yes;
    Version List=TEST;
  }
  PROPERTIES
  {
    OnRun=VAR
            Tmp@1000 : Integer;
          BEGIN
            Tmp := 1;
          END;

  }
  FIELDS
  {
    { 1   ;   ;No.                 ;Code20        ;NotBlank=Yes }
    { 2   ;   ;Description         ;Text50        ;OnValidate=VAR
                                                                  LocalRec@1000 : Record 50951;
                                                                BEGIN
                                                                  LocalRec.SETRANGE("No.","No.");
                                                                END;
                                                                 }
    { 3   ;   ;Amount              ;Decimal       }
    { 4   ;   ;Status              ;Option        ;OptionString=Open,Released }
  }
  KEYS
  {
    {    ;No.                                     ;Clustered=Yes }
  }
  CODE
  {
    VAR
      GlobalRec@1000 : Record 50952;
      GlobalText@1001 : Text[20];
      Msg@1002 : TextConst 'ENU=Hello';

    PROCEDURE PublicCalc@1(Amount@1000 : Decimal) Total@1001 : Decimal;
    VAR
      Subtotal@1002 : Integer;
    BEGIN
      Subtotal := 1;
    END;

    LOCAL PROCEDURE Helper@2(VAR Flag@1000 : Boolean);
    BEGIN
      Flag := TRUE;
    END;

    BEGIN
    END.
  }
}
`

const raceMinimalTableFixture = `OBJECT Table 50961 Minimal Table
{
  FIELDS
  {
    { 1   ;   ;Code                ;Code10        }
    { 2   ;   ;Name                ;Text30        }
  }
}
`

const raceGoroutines = 32

type raceCachedValue struct {
	procs []string
}

type raceSnapshot struct {
	cs     *cal.CodeSection
	trig   []*cal.TriggerDecl
	lines  []int
	schema *TableSchema
	ids    []ElementID
	cached *raceCachedValue
}

func raceParseFixture(t *testing.T, src string) *ObjectFile {
	t.Helper()
	obj, err := Parse([]byte(src))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	return obj
}

func raceMarkerOffsets(t *testing.T, obj *ObjectFile) []int {
	t.Helper()
	markers := []string{"OnRun=", "OnValidate=", "GlobalRec@", "PROCEDURE PublicCalc", "PROCEDURE Helper", "FIELDS"}
	offs := []int{0}
	for _, m := range markers {
		idx := strings.Index(obj.Raw, m)
		if idx < 0 {
			t.Fatalf("marker %q not found in fixture", m)
		}
		offs = append(offs, idx+1)
	}
	return offs
}

func racePublicProcNames(cs *cal.CodeSection) []string {
	if cs == nil {
		return nil
	}
	var names []string
	for _, p := range cs.Procedures {
		if p.IsLocal || p.IsEvent || p.Name == "" {
			continue
		}
		names = append(names, p.Name)
	}
	return names
}

// raceCallAll calls every lazy accessor of obj once. The call order is rotated
// by rot so that concurrent goroutines hit different lazy fields first.
func raceCallAll(obj *ObjectFile, offsets []int, rot int) raceSnapshot {
	var s raceSnapshot
	s.trig = make([]*cal.TriggerDecl, len(obj.Triggers))
	s.lines = make([]int, len(offsets))
	steps := []func(){
		func() { s.cs = obj.CodeSection() },
		func() {
			for i, tr := range obj.Triggers {
				s.trig[i] = obj.ParseTrigger(tr)
			}
		},
		func() {
			for i, off := range offsets {
				s.lines[i] = obj.LineOfOffset(off)
			}
		},
		func() { s.schema = SchemaFromObject(obj) },
		func() { s.ids = obj.AllElementIDs() },
		func() {
			cs := obj.CodeSection()
			v := obj.CachedSymbols(cs, func() any {
				return &raceCachedValue{procs: racePublicProcNames(cs)}
			})
			s.cached = v.(*raceCachedValue)
		},
	}
	for k := range steps {
		steps[(k+rot)%len(steps)]()
	}
	return s
}

func raceHasElement(ids []ElementID, kind string, owner string, value int) bool {
	for _, e := range ids {
		if e.Kind == kind && e.OwnerPath == owner && e.Value == value {
			return true
		}
	}
	return false
}

func TestObjectFileLazyAccessorsRace(t *testing.T) {
	const rounds = 3
	for round := 0; round < rounds; round++ {
		obj := raceParseFixture(t, raceTableFixture)
		offsets := raceMarkerOffsets(t, obj)

		start := make(chan struct{})
		snaps := make([]raceSnapshot, raceGoroutines)
		var wg sync.WaitGroup
		for g := 0; g < raceGoroutines; g++ {
			wg.Add(1)
			go func(g int) {
				defer wg.Done()
				<-start
				snaps[g] = raceCallAll(obj, offsets, g)
			}(g)
		}
		close(start)
		wg.Wait()

		ref := snaps[0]
		if ref.cs == nil || len(ref.cs.Procedures) != 2 {
			t.Fatalf("round %d: CodeSection = %+v, want 2 procedures", round, ref.cs)
		}
		if len(ref.trig) != 2 || ref.trig[0] == nil || ref.trig[1] == nil {
			t.Fatalf("round %d: triggers = %v, want 2 non-nil", round, ref.trig)
		}
		if ref.schema == nil || !ref.schema.HasField("Amount") {
			t.Fatalf("round %d: schema = %+v, want field Amount", round, ref.schema)
		}
		if len(ref.ids) == 0 || ref.cached == nil || !reflect.DeepEqual(ref.cached.procs, []string{"PublicCalc"}) {
			t.Fatalf("round %d: ids=%d cached=%+v", round, len(ref.ids), ref.cached)
		}

		for g := 1; g < raceGoroutines; g++ {
			s := snaps[g]
			if s.cs != ref.cs {
				t.Errorf("round %d goroutine %d: CodeSection pointer differs", round, g)
			}
			if s.schema != ref.schema {
				t.Errorf("round %d goroutine %d: SchemaFromObject pointer differs", round, g)
			}
			if s.cached != ref.cached {
				t.Errorf("round %d goroutine %d: CachedSymbols value differs", round, g)
			}
			for i := range s.trig {
				if s.trig[i] != ref.trig[i] {
					t.Errorf("round %d goroutine %d: ParseTrigger[%d] pointer differs", round, g, i)
				}
			}
			if !reflect.DeepEqual(s.lines, ref.lines) {
				t.Errorf("round %d goroutine %d: lines = %v, want %v", round, g, s.lines, ref.lines)
			}
			if !reflect.DeepEqual(s.ids, ref.ids) {
				t.Errorf("round %d goroutine %d: ElementIDs differ", round, g)
			}
		}
	}
}

func TestObjectFileLazyAccessorsMatchSequential(t *testing.T) {
	seqObj := raceParseFixture(t, raceTableFixture)
	offsets := raceMarkerOffsets(t, seqObj)
	seq := raceCallAll(seqObj, offsets, 0)

	if got := []string{seq.cs.Procedures[0].Name, seq.cs.Procedures[1].Name}; !reflect.DeepEqual(got, []string{"PublicCalc", "Helper"}) {
		t.Fatalf("procedure names = %v", got)
	}
	wantLines := make([]int, len(offsets))
	for i, off := range offsets {
		wantLines[i] = strings.Count(seqObj.Raw[:off], "\n") + 1
	}
	if !reflect.DeepEqual(seq.lines, wantLines) {
		t.Fatalf("LineOfOffset = %v, want %v", seq.lines, wantLines)
	}
	if seq.schema.PrimaryKey == nil || seq.schema.PrimaryKey[0] != "No." {
		t.Fatalf("PrimaryKey = %v, want [No.]", seq.schema.PrimaryKey)
	}
	if !seq.schema.HasProc("PublicCalc") || seq.schema.HasProc("Helper") || !seq.schema.LocalProcs["helper"] {
		t.Fatalf("schema procs = %v, local = %v", seq.schema.Procs, seq.schema.LocalProcs)
	}
	for _, want := range []struct {
		kind, owner string
		value       int
	}{
		{"Object", "", 50950}, {"Field", "FIELDS", 1}, {"Field", "FIELDS", 4},
		{"TextConst", "CODE", 1002}, {"Anchor", "CODE", 1000},
	} {
		if !raceHasElement(seq.ids, want.kind, want.owner, want.value) {
			t.Errorf("ElementIDs missing %s owner=%q value=%d", want.kind, want.owner, want.value)
		}
	}
	for _, e := range seq.ids {
		if e.Start < 0 || e.End > len(seqObj.Raw) || e.Start >= e.End || seqObj.Raw[e.Start:e.End] != strconv.Itoa(e.Value) {
			t.Errorf("ElementID %+v does not span its digits in Raw", e)
		}
	}

	const goroutines = raceGoroutines
	parObj := raceParseFixture(t, raceTableFixture)
	start := make(chan struct{})
	par := make([]raceSnapshot, goroutines)
	var wg sync.WaitGroup
	for g := 0; g < goroutines; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			<-start
			par[g] = raceCallAll(parObj, offsets, g)
		}(g)
	}
	close(start)
	wg.Wait()

	for g := range par {
		if !reflect.DeepEqual(par[g], seq) {
			t.Errorf("goroutine %d: parallel result differs from sequential result", g)
		}
	}
}

func TestObjectFileLazyAccessorsNilReceiver(t *testing.T) {
	var o *ObjectFile
	if got := o.CodeSection(); got != nil {
		t.Errorf("nil CodeSection() = %+v, want nil", got)
	}
	if got := o.LineOfOffset(10); got != 1 {
		t.Errorf("nil LineOfOffset(10) = %d, want 1", got)
	}
	if got := o.AllElementIDs(); got != nil {
		t.Errorf("nil AllElementIDs() = %v, want nil", got)
	}
	if got := SchemaFromObject(nil); got != nil {
		t.Errorf("SchemaFromObject(nil) = %+v, want nil", got)
	}
	tr := TriggerBlock{Name: "OnRun", Raw: "BEGIN\nEND;"}
	td := o.ParseTrigger(tr)
	if td == nil || td.Raw != tr.Raw {
		t.Errorf("nil ParseTrigger(tr) = %+v, want parsed decl with Raw %q", td, tr.Raw)
	}
	if got := o.CachedSymbols(nil, func() any { return 42 }); got != 42 {
		t.Errorf("nil CachedSymbols = %v, want build result 42", got)
	}
}

func TestObjectFileLazyAccessorsWithoutCodeOrTriggers(t *testing.T) {
	obj := raceParseFixture(t, raceMinimalTableFixture)
	if obj.Code != nil || len(obj.Triggers) != 0 {
		t.Fatalf("fixture has CODE=%v triggers=%d, want none", obj.Code != nil, len(obj.Triggers))
	}
	offsets := []int{0, strings.Index(obj.Raw, "FIELDS") + 1}
	synthetic := TriggerBlock{Name: "OnValidate", StartOffset: 7, Raw: "BEGIN\nEND;"}

	type minimalSnapshot struct {
		cs     *cal.CodeSection
		td     *cal.TriggerDecl
		lines  []int
		ids    []ElementID
		schema *TableSchema
		cached *raceCachedValue
	}
	start := make(chan struct{})
	snaps := make([]minimalSnapshot, raceGoroutines)
	var wg sync.WaitGroup
	for g := 0; g < raceGoroutines; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			<-start
			s := &snaps[g]
			s.cs = obj.CodeSection()
			s.td = obj.ParseTrigger(synthetic)
			s.lines = []int{obj.LineOfOffset(offsets[0]), obj.LineOfOffset(offsets[1])}
			s.ids = obj.AllElementIDs()
			s.schema = SchemaFromObject(obj)
			s.cached = obj.CachedSymbols(nil, func() any { return &raceCachedValue{} }).(*raceCachedValue)
		}(g)
	}
	close(start)
	wg.Wait()

	ref := snaps[0]
	if ref.cs != nil {
		t.Errorf("CodeSection() = %+v, want nil without CODE", ref.cs)
	}
	if ref.td == nil || ref.td.Raw != synthetic.Raw {
		t.Errorf("ParseTrigger(synthetic) = %+v", ref.td)
	}
	wantLines := []int{1, strings.Count(obj.Raw[:offsets[1]], "\n") + 1}
	if !reflect.DeepEqual(ref.lines, wantLines) {
		t.Errorf("LineOfOffset = %v, want %v", ref.lines, wantLines)
	}
	if !raceHasElement(ref.ids, "Object", "", 50961) || !raceHasElement(ref.ids, "Field", "FIELDS", 2) {
		t.Errorf("ElementIDs = %+v, want Object 50961 and Field 2", ref.ids)
	}
	if ref.schema == nil || !ref.schema.HasField("Name") || len(ref.schema.Procs) != 0 {
		t.Errorf("SchemaFromObject = %+v, want field Name and no procs", ref.schema)
	}
	if ref.cached == nil {
		t.Errorf("CachedSymbols = nil, want non-nil")
	}

	for g := 1; g < raceGoroutines; g++ {
		s := snaps[g]
		if s.cs != nil || s.td != ref.td || s.schema != ref.schema || s.cached != ref.cached {
			t.Errorf("goroutine %d: lazy result differs from goroutine 0", g)
		}
		if !reflect.DeepEqual(s.lines, ref.lines) || !reflect.DeepEqual(s.ids, ref.ids) {
			t.Errorf("goroutine %d: lines or ElementIDs differ", g)
		}
	}
}

func TestObjectFileParseTriggerCacheKey(t *testing.T) {
	obj := raceParseFixture(t, raceTableFixture)
	if len(obj.Triggers) != 2 {
		t.Fatalf("triggers = %d, want 2", len(obj.Triggers))
	}
	first := obj.ParseTrigger(obj.Triggers[0])
	if again := obj.ParseTrigger(obj.Triggers[0]); again != first {
		t.Errorf("repeated ParseTrigger with the same StartOffset returned a different pointer")
	}
	second := obj.ParseTrigger(obj.Triggers[1])
	if second == first {
		t.Errorf("ParseTrigger with different StartOffset returned the same pointer")
	}
	if second.Raw != obj.Triggers[1].Raw {
		t.Errorf("second trigger Raw mismatch")
	}
}
