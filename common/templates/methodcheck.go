package templates

import (
	"fmt"
	"reflect"
	"strings"
)

// decoderMethods overwrite their receiver with whatever they are given. MarshalNil is a setter on
// embeds of the triggering message, which is shared with the rest of the bot.
var decoderMethods = map[string]bool{
	"MarshalNil":          true,
	"UnmarshalJSON":       true,
	"UnmarshalJSONObject": true,
	"UnmarshalJSONArray":  true,
	"UnmarshalText":       true,
	"UnmarshalBinary":     true,
	"UnmarshalMsgpack":    true,
	"DecodeMsgpack":       true,
	"GobDecode":           true,
	"Scan":                true,
}

// Arguments from these packages give a method access to the database or to the bot's request
// lifetime, which templates never need.
var restrictedArgPkgs = []string{
	"context",
	"database/sql",
	"github.com/volatiletech/sqlboiler",
	"github.com/mediocregopher/radix",
}

// checkTemplateMethod stops templates from calling methods that overwrite or persist values they
// don't own, such as UnmarshalJSON on the triggering message, which is shared with the rest of the
// bot. This applies to this package's types too: CustomCommandInteraction.UnmarshalJSON would let a
// template swap in another server's interaction token.
func checkTemplateMethod(receiver reflect.Value, name string) error {
	if receiver.Kind() == reflect.Interface && !receiver.IsNil() {
		receiver = receiver.Elem()
	}

	typ := receiver.Type()
	base := typ
	if base.Kind() == reflect.Pointer {
		base = base.Elem()
	}

	if decoderMethods[name] || base.PkgPath() == "sync" {
		return fmt.Errorf("calling %s on %s is not allowed", name, base)
	}

	method, ok := typ.MethodByName(name)
	if !ok {
		return nil
	}

	for i := 1; i < method.Type.NumIn(); i++ {
		if hasRestrictedPkg(method.Type.In(i)) {
			return fmt.Errorf("calling %s on %s is not allowed", name, base)
		}
	}

	return nil
}

func hasRestrictedPkg(t reflect.Type) bool {
	for t.Kind() == reflect.Pointer || t.Kind() == reflect.Slice || t.Kind() == reflect.Array {
		t = t.Elem()
	}

	pkg := t.PkgPath()
	for _, restricted := range restrictedArgPkgs {
		if pkg == restricted || strings.HasPrefix(pkg, restricted+"/") {
			return true
		}
	}
	return false
}

// containerMethods walk every container they're given to check it doesn't contain the receiver.
var containerMethods = map[string]bool{
	"Set":         true,
	"Append":      true,
	"AppendSlice": true,
	"Merge":       true,
	"Add":         true,
	"AddSlice":    true,
}

// walkStepsPerOp keeps the charge low enough that re-storing a growing list in a loop stays affordable.
const walkStepsPerOp = 100

// templateMethodCost charges container methods for the values their cycle check walks, which would
// otherwise count as one operation however large the inserted value is. A builder's Set can edit
// anywhere inside it, so it walks the whole builder.
func templateMethodCost(receiver reflect.Value, name string, args []reflect.Value) int {
	if !containerMethods[name] {
		return 0
	}

	walked := args
	if _, ok := receiver.Interface().(*ComponentBuilder); ok && name == "Set" {
		walked = append([]reflect.Value{receiver}, args...)
	}

	return countWalkSteps(MaxOpsPremium*walkStepsPerOp, walked...) / walkStepsPerOp
}
