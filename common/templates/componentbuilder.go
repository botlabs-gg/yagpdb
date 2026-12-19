package templates

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"emperror.dev/errors"
	"github.com/botlabs-gg/yagpdb/v2/lib/discordgo"
	"github.com/vmihailenco/msgpack"
)

const maxStoredValueDepth = 64

var errStoredValueTooDeep = errors.New("componentBuilder value is nested too deeply to store")

// storedComponent carries a discord component through msgpack as its json,
// since plain msgpack encoding drops the component type.
type storedComponent struct {
	JSON []byte
}

func (c *storedComponent) EncodeMsgpack(enc *msgpack.Encoder) error {
	return enc.EncodeBytes(c.JSON)
}

func (c *storedComponent) DecodeMsgpack(dec *msgpack.Decoder) (err error) {
	c.JSON, err = dec.DecodeBytes()
	return
}

func (s *ComponentBuilder) EncodeMsgpack(enc *msgpack.Encoder) error {
	if err := enc.EncodeArrayLen(len(s.Components)); err != nil {
		return err
	}

	for i, key := range s.Components {
		value, err := toStorableValue(s.Values[i], 0)
		if err != nil {
			return err
		}

		if err := enc.EncodeString(key); err != nil {
			return err
		}
		if err := enc.Encode(value); err != nil {
			return err
		}
	}

	return nil
}

func (s *ComponentBuilder) DecodeMsgpack(dec *msgpack.Decoder) error {
	n, err := dec.DecodeArrayLen()
	if err != nil {
		return err
	}

	for range n {
		key, err := dec.DecodeString()
		if err != nil {
			return err
		}

		value, err := dec.DecodeInterface()
		if err != nil {
			return err
		}
		value, err = fromStorableValue(value, 0)
		if err != nil {
			return err
		}

		if _, err := s.Add(key, value); err != nil {
			return err
		}
	}

	return nil
}

// toStorableValue returns a copy of value with every discord component
// replaced by a storedComponent.
func toStorableValue(value any, depth int) (any, error) {
	if depth > maxStoredValueDepth {
		return nil, errStoredValueTooDeep
	}
	depth++

	switch typed := value.(type) {
	case nil, *ComponentBuilder:
		return value, nil
	case discordgo.MessageComponent:
		encoded, err := json.Marshal(typed)
		if err != nil {
			return nil, err
		}
		return &storedComponent{JSON: encoded}, nil
	case *SDict:
		return toStorableValue(*typed, depth)
	case *Dict:
		return toStorableValue(*typed, depth)
	case *Slice:
		return toStorableValue(*typed, depth)
	case SDict:
		converted := make(SDict, len(typed))
		for k, v := range typed {
			storable, err := toStorableValue(v, depth)
			if err != nil {
				return nil, err
			}
			converted[k] = storable
		}
		return converted, nil
	case Dict:
		converted := make(Dict, len(typed))
		for k, v := range typed {
			storable, err := toStorableValue(v, depth)
			if err != nil {
				return nil, err
			}
			converted[k] = storable
		}
		return converted, nil
	case map[string]any:
		converted := make(map[string]any, len(typed))
		for k, v := range typed {
			storable, err := toStorableValue(v, depth)
			if err != nil {
				return nil, err
			}
			converted[k] = storable
		}
		return converted, nil
	}

	val := reflect.ValueOf(value)
	if val.Kind() != reflect.Slice && val.Kind() != reflect.Array {
		return value, nil
	}
	if isPlainElem(val.Type().Elem().Kind()) {
		return value, nil
	}

	converted := make(Slice, val.Len())
	for i := range val.Len() {
		storable, err := toStorableValue(val.Index(i).Interface(), depth)
		if err != nil {
			return nil, err
		}
		converted[i] = storable
	}
	return converted, nil
}

func isPlainElem(kind reflect.Kind) bool {
	switch kind {
	case reflect.Interface, reflect.Pointer, reflect.Struct, reflect.Map, reflect.Slice, reflect.Array:
		return false
	}
	return true
}

// fromStorableValue restores the discord components in a decoded value in
// place.
func fromStorableValue(value any, depth int) (any, error) {
	if depth > maxStoredValueDepth {
		return nil, errStoredValueTooDeep
	}
	depth++

	switch typed := value.(type) {
	case *storedComponent:
		return discordgo.MessageComponentFromJSON(typed.JSON)
	case *SDict:
		return typed, restoreMapValues(*typed, depth)
	case SDict:
		return typed, restoreMapValues(typed, depth)
	case map[string]any:
		return typed, restoreMapValues(typed, depth)
	case *Dict:
		return typed, restoreMapValues(*typed, depth)
	case Dict:
		return typed, restoreMapValues(typed, depth)
	case map[any]any:
		return typed, restoreMapValues(typed, depth)
	case *Slice:
		return typed, restoreSliceValues(*typed, depth)
	case Slice:
		return typed, restoreSliceValues(typed, depth)
	case []any:
		return typed, restoreSliceValues(typed, depth)
	}
	return value, nil
}

func restoreMapValues[K comparable, M ~map[K]any](m M, depth int) error {
	for k, v := range m {
		restored, err := fromStorableValue(v, depth)
		if err != nil {
			return err
		}
		m[k] = restored
	}
	return nil
}

func restoreSliceValues[S ~[]any](s S, depth int) error {
	for i, v := range s {
		restored, err := fromStorableValue(v, depth)
		if err != nil {
			return err
		}
		s[i] = restored
	}
	return nil
}

// componentBuilderFromMessage recreates a builder from a components v2
// message. File components are dropped as they reference attachments of the
// original message, which can't be reused.
func componentBuilderFromMessage(msg *discordgo.Message) (*ComponentBuilder, error) {
	if msg.Flags&discordgo.MessageFlagsIsComponentsV2 == 0 {
		return nil, errors.New("message is not a components v2 message")
	}

	// a json round trip deep copies the components, so later custom id
	// validation can't mutate the original message
	encoded, err := json.Marshal(withoutFileComponents(msg.Components))
	if err != nil {
		return nil, err
	}

	var rawComponents []json.RawMessage
	if err := json.Unmarshal(encoded, &rawComponents); err != nil {
		return nil, err
	}

	builder := &ComponentBuilder{}
	for _, raw := range rawComponents {
		component, err := discordgo.MessageComponentFromJSON(raw)
		if err != nil {
			return nil, err
		}

		key, err := componentBuilderKey(component)
		if err != nil {
			return nil, err
		}
		if _, err := builder.Add(key, component); err != nil {
			return nil, err
		}
	}

	if msg.Flags&discordgo.MessageFlagsSuppressEmbeds != 0 {
		builder.Add("suppress_embeds", true)
	}
	if msg.Flags&discordgo.MessageFlagsSuppressNotifications != 0 {
		builder.Add("silent", true)
	}

	return builder, nil
}

func withoutFileComponents(components []discordgo.TopLevelComponent) []discordgo.TopLevelComponent {
	result := make([]discordgo.TopLevelComponent, 0, len(components))
	for _, component := range components {
		switch typed := component.(type) {
		case *discordgo.ComponentFile:
			continue
		case *discordgo.Container:
			container := *typed
			container.Components = withoutFileComponents(typed.Components)
			component = &container
		case *discordgo.Collapsible:
			collapsible := *typed
			collapsible.Items = make([]discordgo.CollapsibleItem, 0, len(typed.Items))
			for _, item := range typed.Items {
				item.Components = withoutFileComponents(item.Components)
				if len(item.Components) > 0 {
					collapsible.Items = append(collapsible.Items, item)
				}
			}
			if len(collapsible.Items) == 0 {
				continue
			}
			component = &collapsible
		}
		result = append(result, component)
	}
	return result
}

func componentBuilderKey(component discordgo.MessageComponent) (string, error) {
	switch component.(type) {
	case *discordgo.ActionsRow:
		return "interactive_components", nil
	case *discordgo.Section:
		return "section", nil
	case *discordgo.TextDisplay:
		return "text", nil
	case *discordgo.MediaGallery:
		return "gallery", nil
	case *discordgo.Separator:
		return "separator", nil
	case *discordgo.Container:
		return "container", nil
	case *discordgo.Collapsible:
		return "collapsible", nil
	}
	return "", fmt.Errorf("unsupported component type %d in componentBuilder", component.Type())
}

// Builders stored before ComponentBuilder had its own msgpack encoding were
// saved as plain {Components, Values} maps, with any discord component
// flattened into a map keyed by its go field names and no component type.

var legacyComponentTypes = []reflect.Type{
	reflect.TypeFor[discordgo.ActionsRow](),
	reflect.TypeFor[discordgo.Button](),
	reflect.TypeFor[discordgo.SelectMenu](),
	reflect.TypeFor[discordgo.TextInput](),
	reflect.TypeFor[discordgo.Section](),
	reflect.TypeFor[discordgo.TextDisplay](),
	reflect.TypeFor[discordgo.Thumbnail](),
	reflect.TypeFor[discordgo.MediaGallery](),
	reflect.TypeFor[discordgo.ComponentFile](),
	reflect.TypeFor[discordgo.Separator](),
	reflect.TypeFor[discordgo.Container](),
	reflect.TypeFor[discordgo.Label](),
	reflect.TypeFor[discordgo.RadioGroup](),
	reflect.TypeFor[discordgo.CheckboxGroup](),
	reflect.TypeFor[discordgo.Checkbox](),
}

func asStringMap(value any) (map[string]any, bool) {
	switch typed := value.(type) {
	case map[string]any:
		return typed, true
	case SDict:
		return typed, true
	case *SDict:
		return *typed, true
	}
	return nil, false
}

func isLegacyComponentBuilder(m map[string]any) bool {
	if len(m) != 2 {
		return false
	}
	_, hasComponents := m["Components"]
	_, hasValues := m["Values"]
	return hasComponents && hasValues
}

func componentBuilderFromLegacy(m map[string]any, depth int) (*ComponentBuilder, error) {
	keys, err := legacySlice(m["Components"])
	if err != nil {
		return nil, err
	}
	values, err := legacySlice(m["Values"])
	if err != nil {
		return nil, err
	}
	if len(keys) != len(values) {
		return nil, errors.New("stored componentBuilder has mismatched keys and values")
	}

	builder := &ComponentBuilder{}
	for i, key := range keys {
		keyStr, ok := key.(string)
		if !ok {
			return nil, errors.New("stored componentBuilder has a non string key")
		}

		value, err := fromLegacyValue(values[i], depth)
		if err != nil {
			return nil, err
		}
		if _, err := builder.Add(keyStr, value); err != nil {
			return nil, err
		}
	}
	return builder, nil
}

func legacySlice(value any) ([]any, error) {
	switch typed := value.(type) {
	case nil:
		return nil, nil
	case []any:
		return typed, nil
	case Slice:
		return typed, nil
	case *Slice:
		return *typed, nil
	}

	val := reflect.ValueOf(value)
	if val.Kind() != reflect.Slice {
		return nil, errors.New("stored componentBuilder is malformed")
	}
	result := make([]any, val.Len())
	for i := range val.Len() {
		result[i] = val.Index(i).Interface()
	}
	return result, nil
}

func fromLegacyValue(value any, depth int) (any, error) {
	if depth > maxStoredValueDepth {
		return nil, errStoredValueTooDeep
	}
	depth++

	switch typed := value.(type) {
	case map[string]any:
		if isLegacyComponentBuilder(typed) {
			return componentBuilderFromLegacy(typed, depth)
		}
		if typ, ok := matchLegacyComponentType(typed); ok {
			return legacyComponent(typ, typed, depth)
		}
		return typed, restoreLegacyMapValues(typed, depth)
	case *SDict:
		return typed, restoreLegacyMapValues(*typed, depth)
	case *Dict:
		return typed, restoreLegacyMapValues(*typed, depth)
	case map[any]any:
		return typed, restoreLegacyMapValues(typed, depth)
	case *Slice:
		return typed, restoreLegacySliceValues(*typed, depth)
	case []any:
		return typed, restoreLegacySliceValues(typed, depth)
	}
	return value, nil
}

func restoreLegacyMapValues[K comparable, M ~map[K]any](m M, depth int) error {
	for k, v := range m {
		restored, err := fromLegacyValue(v, depth)
		if err != nil {
			return err
		}
		m[k] = restored
	}
	return nil
}

func restoreLegacySliceValues[S ~[]any](s S, depth int) error {
	for i, v := range s {
		restored, err := fromLegacyValue(v, depth)
		if err != nil {
			return err
		}
		s[i] = restored
	}
	return nil
}

// matchLegacyComponentType picks the component type whose exported fields
// cover all keys of m with the fewest fields left over, so components saved
// before a field was added to discordgo still match.
func matchLegacyComponentType(m map[string]any) (reflect.Type, bool) {
	if len(m) == 0 {
		return nil, false
	}

	var best reflect.Type
	bestExtra := -1
	for _, typ := range legacyComponentTypes {
		fields := exportedFieldNames(typ)
		covered := true
		for key := range m {
			if !fields[key] {
				covered = false
				break
			}
		}
		if !covered {
			continue
		}

		extra := len(fields) - len(m)
		if bestExtra == -1 || extra < bestExtra {
			best, bestExtra = typ, extra
		}
	}
	return best, best != nil
}

func exportedFieldNames(typ reflect.Type) map[string]bool {
	names := make(map[string]bool, typ.NumField())
	for f := range typ.Fields() {
		if f.IsExported() {
			names[f.Name] = true
		}
	}
	return names
}

func legacyComponent(typ reflect.Type, m map[string]any, depth int) (discordgo.MessageComponent, error) {
	converted, err := legacyToJSONValue(typ, m, depth)
	if err != nil {
		return nil, err
	}

	encoded, err := json.Marshal(converted)
	if err != nil {
		return nil, err
	}

	component := reflect.New(typ)
	if err := json.Unmarshal(encoded, component.Interface()); err != nil {
		return nil, fmt.Errorf("failed recovering stored %s: %w", typ.Name(), err)
	}
	return component.Interface().(discordgo.MessageComponent), nil
}

// legacyToJSONValue converts a value saved under go field names into the
// shape typ expects in json.
func legacyToJSONValue(typ reflect.Type, value any, depth int) (any, error) {
	if depth > maxStoredValueDepth {
		return nil, errStoredValueTooDeep
	}
	depth++

	if value == nil {
		return nil, nil
	}

	switch typ.Kind() {
	case reflect.Pointer:
		return legacyToJSONValue(typ.Elem(), value, depth)
	case reflect.Interface:
		m, ok := value.(map[string]any)
		if !ok {
			return nil, errors.New("stored component is malformed")
		}
		componentType, ok := matchLegacyComponentType(m)
		if !ok {
			return nil, errors.New("stored component has an unknown type")
		}
		return legacyComponent(componentType, m, depth)
	case reflect.Slice, reflect.Array:
		items, err := legacySlice(value)
		if err != nil {
			return nil, err
		}
		converted := make([]any, len(items))
		for i, item := range items {
			if converted[i], err = legacyToJSONValue(typ.Elem(), item, depth); err != nil {
				return nil, err
			}
		}
		return converted, nil
	case reflect.Struct:
		m, ok := value.(map[string]any)
		if !ok {
			return nil, errors.New("stored component is malformed")
		}
		converted := make(map[string]any, len(m))
		for field := range typ.Fields() {
			fieldValue, present := m[field.Name]
			if !field.IsExported() || !present {
				continue
			}

			name, opts, _ := strings.Cut(field.Tag.Get("json"), ",")
			if name == "-" {
				continue
			}
			if name == "" {
				name = field.Name
			}

			jsonValue, err := legacyToJSONValue(field.Type, fieldValue, depth)
			if err != nil {
				return nil, err
			}
			if jsonValue != nil && strings.Contains(opts, "string") {
				jsonValue = fmt.Sprint(jsonValue)
			}
			converted[name] = jsonValue
		}
		return converted, nil
	}
	return value, nil
}

const maxComponentEditDepth = 64

type componentEdit struct {
	customID    string
	replacement any
	depth       int
}

func (e *componentEdit) matches(id string) bool {
	return strings.TrimPrefix(id, TemplateCustomIDPrefix) == e.customID
}

func (s *ComponentBuilder) editByCustomID(customID string, edit *componentEdit) error {
	edit.customID = strings.TrimPrefix(customID, TemplateCustomIDPrefix)
	if edit.customID == "" {
		return errors.New("no custom_id provided")
	}

	edited, found, err := edit.builder(s)
	if err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("no component with custom_id %q found", edit.customID)
	}

	s.Components = edited.Components
	s.Values = edited.Values
	return nil
}

// apply returns value with the matching component replaced or removed. remove
// reports that value itself should be dropped from its parent, either because
// it is the deleted component or because it is left empty.
func (e *componentEdit) apply(value any) (result any, found, remove bool, err error) {
	if e.depth > maxComponentEditDepth {
		return nil, false, false, errStoredValueTooDeep
	}
	e.depth++
	defer func() { e.depth-- }()

	switch typed := value.(type) {
	case nil:
		return value, false, false, nil
	case *discordgo.Button:
		return e.leaf(value, typed.CustomID)
	case *discordgo.SelectMenu:
		return e.leaf(value, typed.CustomID)
	case *discordgo.ActionsRow:
		return e.actionsRow(typed)
	case *discordgo.Section:
		return e.section(typed)
	case *discordgo.Container:
		return e.container(typed)
	case *discordgo.Collapsible:
		return e.collapsible(typed)
	case *discordgo.OverflowMenu:
		return e.overflowMenu(typed)
	case *ComponentBuilder:
		edited, found, err := e.builder(typed)
		return edited, found, found && len(edited.Components) == 0, err
	}

	if m, ok := asStringMap(value); ok {
		return e.stringMap(value, m)
	}

	val := reflect.ValueOf(value)
	if val.Kind() == reflect.Slice || val.Kind() == reflect.Array {
		return e.slice(value, val)
	}
	return value, false, false, nil
}

func (e *componentEdit) leaf(value any, customID string) (any, bool, bool, error) {
	if !e.matches(customID) {
		return value, false, false, nil
	}
	if e.replacement == nil {
		return nil, true, true, nil
	}
	return e.replacement, true, false, nil
}

func (e *componentEdit) builder(b *ComponentBuilder) (*ComponentBuilder, bool, error) {
	for i, v := range b.Values {
		result, found, remove, err := e.apply(v)
		if err != nil {
			return nil, false, err
		}
		if !found {
			continue
		}

		edited := &ComponentBuilder{
			Components: slices.Clone(b.Components),
			Values:     slices.Clone(b.Values),
		}
		if remove {
			edited.Components = slices.Delete(edited.Components, i, i+1)
			edited.Values = slices.Delete(edited.Values, i, i+1)
		} else {
			edited.Values[i] = result
		}
		return edited, true, nil
	}
	return b, false, nil
}

func (e *componentEdit) slice(value any, val reflect.Value) (any, bool, bool, error) {
	for i := range val.Len() {
		result, found, remove, err := e.apply(val.Index(i).Interface())
		if err != nil {
			return nil, false, false, err
		}
		if !found {
			continue
		}

		edited := make(Slice, 0, val.Len())
		for j := range val.Len() {
			switch {
			case j != i:
				edited = append(edited, val.Index(j).Interface())
			case !remove:
				edited = append(edited, result)
			}
		}
		return edited, true, len(edited) == 0, nil
	}
	return value, false, false, nil
}

func (e *componentEdit) stringMap(value any, m map[string]any) (any, bool, bool, error) {
	for k, v := range m {
		if strings.EqualFold(k, "custom_id") {
			return e.leaf(value, ToString(v))
		}
	}

	for k, v := range m {
		result, found, remove, err := e.apply(v)
		if err != nil {
			return nil, false, false, err
		}
		if !found {
			continue
		}
		if remove && (strings.EqualFold(k, "button") || strings.EqualFold(k, "overflow_menu")) {
			return nil, false, false, errors.New("a section's accessory can't be deleted, replace it with .Set instead")
		}

		edited := make(SDict, len(m))
		for key, val := range m {
			edited[key] = val
		}
		if remove {
			delete(edited, k)
		} else {
			edited[k] = result
		}
		return edited, true, false, nil
	}
	return value, false, false, nil
}

func (e *componentEdit) actionsRow(row *discordgo.ActionsRow) (any, bool, bool, error) {
	for i, c := range row.Components {
		result, found, remove, err := e.apply(c)
		if err != nil {
			return nil, false, false, err
		}
		if !found {
			continue
		}

		edited := *row
		edited.Components = slices.Clone(row.Components)
		if remove {
			edited.Components = slices.Delete(edited.Components, i, i+1)
			return &edited, true, len(edited.Components) == 0, nil
		}

		component, err := toInteractiveComponent(c, result)
		if err != nil {
			return nil, false, false, err
		}
		edited.Components[i] = component
		return &edited, true, false, nil
	}
	return row, false, false, nil
}

func (e *componentEdit) section(section *discordgo.Section) (any, bool, bool, error) {
	result, found, remove, err := e.apply(section.Accessory)
	if err != nil || !found {
		return section, false, false, err
	}
	if remove {
		return nil, false, false, errors.New("a section's accessory can't be deleted, replace it with .Set instead")
	}

	component, err := toInteractiveComponent(section.Accessory, result)
	if err != nil {
		return nil, false, false, err
	}
	accessory, ok := component.(discordgo.AccessoryComponent)
	if !ok {
		return nil, false, false, errors.New("component can't be used as a section accessory")
	}

	edited := *section
	edited.Accessory = accessory
	return &edited, true, false, nil
}

func (e *componentEdit) container(container *discordgo.Container) (any, bool, bool, error) {
	for i, c := range container.Components {
		result, found, remove, err := e.apply(c)
		if err != nil {
			return nil, false, false, err
		}
		if !found {
			continue
		}

		edited := *container
		edited.Components = slices.Clone(container.Components)
		if remove {
			edited.Components = slices.Delete(edited.Components, i, i+1)
		} else {
			edited.Components[i] = result.(discordgo.TopLevelComponent)
		}
		return &edited, true, false, nil
	}
	return container, false, false, nil
}

func (e *componentEdit) collapsible(collapsible *discordgo.Collapsible) (any, bool, bool, error) {
	for i, item := range collapsible.Items {
		for j, c := range item.Components {
			result, found, remove, err := e.apply(c)
			if err != nil {
				return nil, false, false, err
			}
			if !found {
				continue
			}

			editedItem := item
			editedItem.Components = slices.Clone(item.Components)
			if remove {
				editedItem.Components = slices.Delete(editedItem.Components, j, j+1)
			} else {
				editedItem.Components[j] = result.(discordgo.TopLevelComponent)
			}

			edited := *collapsible
			edited.Items = slices.Clone(collapsible.Items)
			if len(editedItem.Components) == 0 {
				edited.Items = slices.Delete(edited.Items, i, i+1)
			} else {
				edited.Items[i] = editedItem
			}
			return &edited, true, len(edited.Items) == 0, nil
		}
	}
	return collapsible, false, false, nil
}

func (e *componentEdit) overflowMenu(menu *discordgo.OverflowMenu) (any, bool, bool, error) {
	for g, group := range menu.Groups {
		for i, item := range group.Components {
			if !e.matches(item.CustomID) {
				continue
			}

			items := slices.Clone(group.Components)
			if e.replacement == nil {
				items = slices.Delete(items, i, i+1)
			} else {
				replacement, err := createMenuActionItem(e.replacement)
				if err != nil {
					return nil, false, false, err
				}
				items[i] = replacement
			}

			edited := *menu
			edited.Groups = slices.Clone(menu.Groups)
			if len(items) == 0 {
				edited.Groups = slices.Delete(edited.Groups, g, g+1)
			} else {
				edited.Groups[g].Components = items
			}
			return &edited, true, len(edited.Groups) == 0, nil
		}
	}
	return menu, false, false, nil
}

func toInteractiveComponent(previous, replacement any) (discordgo.InteractiveComponent, error) {
	if component, ok := replacement.(discordgo.InteractiveComponent); ok {
		return component, nil
	}
	if _, ok := previous.(*discordgo.SelectMenu); ok {
		return CreateSelectMenu(replacement)
	}
	if _, ok := previous.(*discordgo.OverflowMenu); ok {
		return CreateOverflowMenu(replacement)
	}
	return CreateButton(replacement)
}
