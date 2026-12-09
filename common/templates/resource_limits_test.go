package templates

import (
	"bytes"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/botlabs-gg/yagpdb/v2/lib/discordgo"
	"github.com/botlabs-gg/yagpdb/v2/lib/template"
)

func TestPrintfWidthCountsTowardsLimit(t *testing.T) {
	printf := withOutputLimitF(fmt.Sprintf, MaxStringLength)

	format := strings.Repeat("%1000000[1]d", 50)
	if _, err := printf(format, 1); err == nil {
		t.Fatal("expected a format that pads to 50MB to be rejected")
	}

	if _, err := printf("%*d", 5000000, 1); err == nil {
		t.Fatal("expected a * width beyond the limit to be rejected")
	}

	out, err := printf("%5.2f|%-8s|%03d|%%|%[1]v", 3.14159, "ab", 7)
	if err != nil {
		t.Fatalf("normal format rejected: %v", err)
	}
	if out != " 3.14|ab      |007|%|3.14159" {
		t.Fatalf("unexpected output %q", out)
	}
}

func TestPrintfWidthAppliesToEveryElement(t *testing.T) {
	printf := withOutputLimitF(fmt.Sprintf, MaxStringLength)

	seq, err := sequence(0, 100)
	if err != nil {
		t.Fatal(err)
	}
	// rejected before formatting, not after building the padded output
	if _, err := printf("%990000d", seq); err == nil || strings.Contains(err.Error(), "length") {
		t.Fatalf("expected a width padding every element of a slice to be rejected up front, got %v", err)
	}
	if _, err := printf("%990000d", SDict{"a": 1, "b": 2}); err == nil || strings.Contains(err.Error(), "length") {
		t.Fatalf("expected a width padding every map value to be rejected up front, got %v", err)
	}

	out, err := printf("%3d", []int{1, 2})
	if err != nil || out != "[  1   2]" {
		t.Fatalf("small padded slice gave %q, %v", out, err)
	}
}

func TestEscapersAreLimited(t *testing.T) {
	big := strings.Repeat("<", MaxStringLength/2)
	for _, name := range []string{"html", "js", "urlquery"} {
		escaper := StandardFuncMap[name].(func(...any) (string, error))
		if _, err := escaper(big); err == nil {
			t.Errorf("%s: expected output past the limit to be rejected", name)
		}
		if out, err := escaper("<a>"); err != nil || out == "" {
			t.Errorf("%s: small input gave %q, %v", name, out, err)
		}
	}
}

func aliasedSlice(depth int) Slice {
	x := Slice{"a"}
	for range depth {
		x = Slice{x, x}
	}
	return x
}

func TestCycleCheckIsLinearOnAliasedValues(t *testing.T) {
	dag := aliasedSlice(60)

	start := time.Now()
	if _, err := (Slice{}).Append(dag); err != nil {
		t.Fatalf("an aliased but acyclic value was reported as a cycle: %v", err)
	}
	d := SDict{}
	if _, err := d.Set("k", dag); err != nil {
		t.Fatalf("an aliased but acyclic value was reported as a cycle: %v", err)
	}
	if took := time.Since(start); took > time.Second {
		t.Fatalf("cycle check took %s on an aliased value", took)
	}
}

func TestCycleCheckStillFindsCycles(t *testing.T) {
	s := Slice{"a", "b"}
	if _, err := s.Set(0, s); err == nil {
		t.Fatal("expected a slice containing itself to be rejected")
	}

	inner := SDict{}
	outer := SDict{"inner": inner}
	if _, err := inner.Set("outer", outer); err == nil {
		t.Fatal("expected two dicts containing each other to be rejected")
	}
}

func TestMergeRejectsCycles(t *testing.T) {
	sd := SDict{}
	if _, err := sd.Merge(SDict{"self": sd}); err == nil {
		t.Fatal("expected merging an sdict into itself to be rejected")
	}

	d := Dict{}
	if _, err := d.Merge(Dict{"self": d}); err == nil {
		t.Fatal("expected merging a dict into itself to be rejected")
	}

	shared := SDict{"x": 1}
	if _, err := (SDict{}).Merge(SDict{"a": shared, "b": shared}); err != nil {
		t.Fatalf("an acyclic merge was rejected: %v", err)
	}
}

func TestCycleCheckFollowsMapKeys(t *testing.T) {
	builder := &ComponentBuilder{}
	d := Dict{}
	if _, err := d.Set(builder, "v"); err != nil {
		t.Fatalf("an acyclic builder key was reported as a cycle: %v", err)
	}
	if _, err := builder.Add("k", d); err == nil {
		t.Fatal("expected a builder holding a dict keyed by itself to be rejected")
	}

	builder = &ComponentBuilder{}
	d = Dict{}
	if _, err := builder.Add("k", d); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if _, err := d.Set(builder, "v"); err == nil {
		t.Fatal("expected keying a dict by a builder that holds it to be rejected")
	}

	shared := &ComponentBuilder{}
	if _, err := (Dict{shared: 1, "a": shared}).Set("b", Slice{shared}); err != nil {
		t.Fatalf("an aliased but acyclic key was reported as a cycle: %v", err)
	}
}

func TestSendTemplateDataCheckIsLinear(t *testing.T) {
	c := &Context{Data: map[string]any{"x": 1}}

	start := time.Now()
	if c.containsContextData(aliasedSlice(60)) {
		t.Fatal("unexpected match")
	}
	if took := time.Since(start); took > time.Second {
		t.Fatalf("context data check took %s on an aliased value", took)
	}

	if !c.containsContextData(SDict{"a": Slice{c.Data}}) {
		t.Fatal("expected the context data to be found")
	}
}

func TestSplitIsChargedAgainstAllocLimit(t *testing.T) {
	tmpl := template.Must(template.New("t").Funcs(map[string]any{"split": strings.Split}).Parse(`{{$x := split .S ""}}`)).
		MaxAllocBytes(1 << 20)

	_, err := tmpl.ExecuteCountingAlloc(&bytes.Buffer{}, map[string]any{"S": strings.Repeat("a", 1<<20)})
	if err == nil || !strings.Contains(err.Error(), "exceeded max memory allocation") {
		t.Fatalf("expected split into 1M strings to exceed a 1MB budget, got %v", err)
	}
}

func TestRangeErrorDoesNotFormatTheValue(t *testing.T) {
	tmpl := template.Must(template.New("t").Parse(`{{range .}}{{end}}`))

	start := time.Now()
	_, err := tmpl.ExecuteCountingAlloc(&bytes.Buffer{}, &ComponentBuilder{Values: []any{aliasedSlice(60)}})
	if err == nil || !strings.Contains(err.Error(), "range can't iterate over templates.ComponentBuilder") {
		t.Fatalf("unexpected error %v", err)
	}
	if took := time.Since(start); took > time.Second {
		t.Fatalf("range error took %s", took)
	}
}

func TestNestedExecutionSharesBudget(t *testing.T) {
	run := func(n int) error {
		c := &Context{Data: map[string]any{"S": make([]int, n)}, CurrentFrame: &ContextFrame{}}
		nested := func() (string, error) {
			parent := c.CurrentFrame.parsedTemplate
			defer func() { c.CurrentFrame.parsedTemplate = parent }()
			c.CurrentFrame.parsedTemplate = parent.Lookup("child")
			return c.executeParsed()
		}
		tmpl, err := template.New("t").Funcs(map[string]any{"nested": nested}).
			Parse(`{{define "child"}}{{range .S}}{{end}}{{end}}{{range .S}}{{end}}{{nested}}{{nested}}`)
		if err != nil {
			t.Fatal(err)
		}
		c.CurrentFrame.parsedTemplate = tmpl
		_, err = c.executeParsed()
		return err
	}

	if err := run(MaxOpsNormal / 6); err != nil {
		t.Fatalf("nested executions within the budget failed: %v", err)
	}
	if err := run(MaxOpsNormal / 2); err == nil || !strings.Contains(err.Error(), "exceeded max operations") {
		t.Fatalf("expected nested executions to share one op budget, got %v", err)
	}
}

func TestDescribeInputDoesNotExpandContainers(t *testing.T) {
	if got := describeInput(aliasedSlice(60)); got != "templates.Slice" {
		t.Fatalf("unexpected %q", got)
	}
	if got := describeInput("role name"); got != "role name" {
		t.Fatalf("unexpected %q", got)
	}
}

func TestJSONToSdictCountsTowardsAllocLimit(t *testing.T) {
	ctx := NewContext(nil, nil, nil)
	ctx.Msg = &discordgo.Message{}

	ctx.Data["J"] = `{"a":[` + strings.Repeat(`{"b":1},`, 20000) + `{"b":1}]}`
	_, err := ctx.Execute(`{{$s := cslice}}{{range seq 0 200}}{{$s = $s.Append (jsonToSdict $.J)}}{{end}}`)
	if err == nil || !strings.Contains(err.Error(), "max memory allocation") {
		t.Fatalf("expected decoding many tiny objects in a loop to hit the allocation limit, got %v", err)
	}
}

func TestJSONToSdictChargesRealisticDataModestly(t *testing.T) {
	ctx := NewContext(nil, nil, nil)
	ctx.Msg = &discordgo.Message{}

	ctx.Data["J"] = `{"users":[` + strings.Repeat(`{"name":"someone","xp":12345,"level":12,"joined":"2024-01-01T00:00:00Z"},`, 1500) + `{"xp":1}]}`
	_, err := ctx.Execute(`{{range seq 0 100}}{{$d := jsonToSdict $.J}}{{end}}`)
	if err != nil {
		t.Fatalf("expected decoding ordinary stored data repeatedly to stay within limits, got %v", err)
	}
}

func TestAppendIntoSharedCapacityCycle(t *testing.T) {
	base := Slice{1, 2, 3}
	base = append(base[:3:3], nil)[:3] // spare capacity, so appends share the backing array

	a, err := base.Append(Slice{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := base.Append(a); err == nil {
		t.Fatal("expected appending into capacity shared with the appended value to be rejected")
	}

	s := Slice{1, 2}
	if _, err := s.Append(s); err != nil {
		t.Fatalf("appending a slice to a copy of itself isn't a cycle: %v", err)
	}
}

func TestBuildingLargeContainersStaysCheap(t *testing.T) {
	ctx := NewContext(nil, nil, nil)
	ctx.Msg = &discordgo.Message{}

	_, err := ctx.Execute(`{{$s := cslice}}{{range seq 0 5000}}{{$s = $s.Append (sdict "a" 1 "b" (cslice 1 2))}}{{end}}{{len $s}}`)
	if err != nil {
		t.Fatalf("building a list of 5000 dicts failed: %v", err)
	}
}

func TestRepeatedlyInsertingLargeValueCostsOps(t *testing.T) {
	ctx := NewContext(nil, nil, nil)
	ctx.Msg = &discordgo.Message{}

	big := make(Slice, 5000)
	for i := range big {
		big[i] = Slice{1}
	}
	cost := templateMethodCost(reflect.ValueOf(SDict{}), "Set", []reflect.Value{reflect.ValueOf("x"), reflect.ValueOf(big)})
	if cost < 50 || cost > 101 {
		t.Fatalf("expected inserting a value with 10k entries to cost about 100 operations, got %d", cost)
	}

	small := templateMethodCost(reflect.ValueOf(SDict{}), "Set", []reflect.Value{reflect.ValueOf("x"), reflect.ValueOf(Slice{1, 2, 3})})
	if small != 0 {
		t.Fatalf("expected small inserts to be free, got %d", small)
	}
}

func TestRestoringGrowingListInLoopStaysWithinLimits(t *testing.T) {
	ctx := NewContext(nil, nil, nil)
	ctx.Msg = &discordgo.Message{}

	_, err := ctx.Execute(`{{$d := sdict "items" cslice}}{{range seq 0 2000}}{{$d.Set "items" ($d.items.Append (sdict "n" .))}}{{end}}`)
	if err != nil {
		t.Fatalf("expected re-storing a growing list to stay within limits, got %v", err)
	}
}
