package testscenarios

import (
	"reflect"
	"testing"
)

func TestMergePackDeduplicatesAndPreservesOrder(t *testing.T) {
	existing := make([]PackItem, 2, 4)
	existing[0] = PackItem{CodeunitID: 50100, CodeunitName: "Sales Tests", MethodName: "TestPost", Path: "c50100.txt", MethodLine: 10, ScenarioID: "1", ScenarioTitle: "Post", Features: []string{"Sales"}, Format: "ripside"}
	existing[1] = PackItem{CodeunitID: 50101, CodeunitName: "Purchase Tests", MethodName: "TestReceive", Path: "c50101.txt", MethodLine: 20, ScenarioID: "2", ScenarioTitle: "Receive", Features: []string{"Purchase"}, Format: "microsoft-atdd"}
	existingSnapshot := append([]PackItem(nil), existing...)

	additions := []TestScenario{
		{CodeunitID: 50100, CodeunitName: "Sales Tests", MethodName: "testpost", Path: "c50100.txt", MethodLine: 15, ScenarioID: "dup", ScenarioTitle: "Duplicate case-insensitive"},
		{CodeunitID: 50200, CodeunitName: "Order Tests", MethodName: "TestOrder", Path: "c50200.txt", MethodLine: 30, ScenarioID: "3", ScenarioTitle: "Order", Features: []string{"Order"}, Format: "ripside"},
		{CodeunitID: 50201, CodeunitName: "Changed Tests", MethodName: "TestChanged", Path: "c50201.txt", MethodLine: 40, ScenarioID: "4", ScenarioTitle: "Changed", Features: []string{"Order", "Changed"}, Format: "ripside"},
		{CodeunitID: 50101, CodeunitName: "Purchase Tests", MethodName: "TESTRECEIVE", Path: "c50101.txt", MethodLine: 25, ScenarioID: "dup2", ScenarioTitle: "Duplicate existing"},
	}

	got := MergePack(existing, additions)
	if len(got) != 4 {
		t.Fatalf("len(got) = %d, want 4: %#v", len(got), got)
	}
	wantMethods := []string{"TestPost", "TestReceive", "TestOrder", "TestChanged"}
	wantIDs := []int{50100, 50101, 50200, 50201}
	for i := range wantMethods {
		if got[i].MethodName != wantMethods[i] || got[i].CodeunitID != wantIDs[i] {
			t.Fatalf("got[%d] = %+v, want %s/%d", i, got[i], wantMethods[i], wantIDs[i])
		}
	}
	if !reflect.DeepEqual(got[2].Features, []string{"Order"}) || got[2].ScenarioID != "3" || got[2].Format != "ripside" || got[2].MethodLine != 30 {
		t.Fatalf("converted addition = %+v", got[2])
	}

	// Original slices/items must not be mutated.
	if !reflect.DeepEqual(existing, existingSnapshot) {
		t.Fatalf("existing mutated: %#v", existing)
	}
	if existing[:cap(existing)][2].MethodName != "" {
		t.Fatalf("MergePack wrote into existing backing array: %#v", existing[:cap(existing)])
	}

	// Feature slices are copied.
	additions[0].Features = []string{"Mutated"}
	if got[0].Features[0] != "Sales" {
		t.Fatalf("PackItem Features aliases existing slice: %#v", got[0].Features)
	}

	// Multiple merge rounds behave like a growing pack.
	round1 := MergePack(nil, additions[1:2])
	round2 := MergePack(round1, []TestScenario{additions[1], additions[2], additions[3]})
	if len(round2) != 3 || round2[0].MethodName != "TestOrder" || round2[1].MethodName != "TestChanged" || round2[2].MethodName != "TESTRECEIVE" {
		t.Fatalf("round2 = %#v", round2)
	}
}

func TestBuildCodeunitFilter(t *testing.T) {
	items := []PackItem{
		{CodeunitID: 137082},
		{CodeunitID: 134000},
		{CodeunitID: 0},
		{CodeunitID: 134000},
		{CodeunitID: -5},
		{CodeunitID: 134074},
	}
	if got := BuildCodeunitFilter(items); got != "134000|134074|137082" {
		t.Fatalf("BuildCodeunitFilter = %q", got)
	}
	if got := BuildCodeunitFilter(nil); got != "" {
		t.Fatalf("BuildCodeunitFilter(nil) = %q", got)
	}
}
