package discordgo

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/sirupsen/logrus"
)

// ComponentType is type of component.
type ComponentType uint

// MessageComponent types.
const (
	ActionsRowComponent            ComponentType = 1
	ButtonComponent                ComponentType = 2
	SelectMenuComponent            ComponentType = 3
	TextInputComponent             ComponentType = 4
	UserSelectMenuComponent        ComponentType = 5
	RoleSelectMenuComponent        ComponentType = 6
	MentionableSelectMenuComponent ComponentType = 7
	ChannelSelectMenuComponent     ComponentType = 8
	SectionComponent               ComponentType = 9
	TextDisplayComponent           ComponentType = 10
	ThumbnailComponent             ComponentType = 11
	MediaGalleryComponent          ComponentType = 12
	FileComponent                  ComponentType = 13
	SeparatorComponent             ComponentType = 14
	ActivityContentComponent       ComponentType = 16
	ContainerComponent             ComponentType = 17
	LabelComponent                 ComponentType = 18
	RadioGroupComponent            ComponentType = 21
	CheckboxGroupComponent         ComponentType = 22
	CheckboxComponent              ComponentType = 23
	CollapsibleComponent           ComponentType = 24
	OverflowMenuComponent          ComponentType = 25
	MenuActionItemComponent        ComponentType = 26
	ColorPickerComponent           ComponentType = 28
)

// MessageComponent is a base interface for all message components.
type MessageComponent interface {
	json.Marshaler
	Type() ComponentType
}

type unmarshalableMessageComponent struct {
	MessageComponent
}

// UnmarshalJSON is a helper function to unmarshal MessageComponent object.
func (umc *unmarshalableMessageComponent) UnmarshalJSON(src []byte) error {
	var v struct {
		Type ComponentType `json:"type"`
	}
	err := json.Unmarshal(src, &v)
	if err != nil {
		return err
	}

	switch v.Type {
	case ActionsRowComponent:
		umc.MessageComponent = &ActionsRow{}
	case ButtonComponent:
		umc.MessageComponent = &Button{}
	case SelectMenuComponent, ChannelSelectMenuComponent, UserSelectMenuComponent,
		RoleSelectMenuComponent, MentionableSelectMenuComponent:
		umc.MessageComponent = &SelectMenu{}
	case TextInputComponent:
		umc.MessageComponent = &TextInput{}
	case SectionComponent:
		umc.MessageComponent = &Section{}
	case TextDisplayComponent:
		umc.MessageComponent = &TextDisplay{}
	case ThumbnailComponent:
		umc.MessageComponent = &Thumbnail{}
	case MediaGalleryComponent:
		umc.MessageComponent = &MediaGallery{}
	case FileComponent:
		umc.MessageComponent = &ComponentFile{}
	case SeparatorComponent:
		umc.MessageComponent = &Separator{}
	case ContainerComponent:
		umc.MessageComponent = &Container{}
	case LabelComponent:
		umc.MessageComponent = &Label{}
	case RadioGroupComponent:
		umc.MessageComponent = &RadioGroup{}
	case CheckboxGroupComponent:
		umc.MessageComponent = &CheckboxGroup{}
	case CheckboxComponent:
		umc.MessageComponent = &Checkbox{}
	case CollapsibleComponent:
		umc.MessageComponent = &Collapsible{}
	case OverflowMenuComponent:
		umc.MessageComponent = &OverflowMenu{}
	case ColorPickerComponent:
		umc.MessageComponent = &ColorPicker{}
	default:
		logrus.Warnf("unknown component type: %d", v.Type)
		umc.MessageComponent = &UnknownComponent{}
	}
	return json.Unmarshal(src, umc.MessageComponent)
}

// MessageComponentFromJSON is a helper function for unmarshaling message components
func MessageComponentFromJSON(b []byte) (MessageComponent, error) {
	var u unmarshalableMessageComponent
	err := u.UnmarshalJSON(b)
	if err != nil {
		return nil, fmt.Errorf("failed to unmarshal into MessageComponent: %w", err)
	}
	return u.MessageComponent, nil
}

// UnknownComponent holds a component type this library doesn't know yet. It keeps the raw json so the
// component survives being marshaled again, and fits wherever a component can go so it never breaks decoding
// the message around it.
type UnknownComponent struct {
	ComponentType ComponentType
	Raw           json.RawMessage
}

func (r UnknownComponent) Type() ComponentType    { return r.ComponentType }
func (UnknownComponent) IsTopLevel() bool         { return true }
func (UnknownComponent) IsModalSupported() bool   { return false }
func (UnknownComponent) IsInteractive() bool      { return false }
func (UnknownComponent) IsAllowedInLabel() bool   { return false }
func (UnknownComponent) IsSectionComponent() bool { return true }
func (UnknownComponent) IsAccessory() bool        { return true }

// TopLevelComponent is an interface for message components which can be used on the top level of a message.
type TopLevelComponent interface {
	MessageComponent
	IsTopLevel() bool
	IsModalSupported() bool
}

// InteractiveComponent is an interface for message components which can be interacted with.
type InteractiveComponent interface {
	MessageComponent
	IsInteractive() bool
	IsAllowedInLabel() bool
}

func (r UnknownComponent) MarshalJSON() ([]byte, error) {
	if len(r.Raw) > 0 {
		return r.Raw, nil
	}
	return json.Marshal(struct {
		Type ComponentType `json:"type"`
	}{r.ComponentType})
}

func (r *UnknownComponent) UnmarshalJSON(data []byte) error {
	var v struct {
		Type ComponentType `json:"type"`
	}
	if err := json.Unmarshal(data, &v); err != nil {
		return err
	}

	r.ComponentType = v.Type
	r.Raw = append(json.RawMessage(nil), data...)
	return nil
}

// ActionsRow is a container for interactive components within one row.
type ActionsRow struct {
	Components []InteractiveComponent `json:"components"`
}

// MarshalJSON is a method for marshaling ActionsRow to a JSON object.
func (r ActionsRow) MarshalJSON() ([]byte, error) {
	type actionsRow ActionsRow

	return json.Marshal(struct {
		actionsRow
		Type ComponentType `json:"type"`
	}{
		actionsRow: actionsRow(r),
		Type:       r.Type(),
	})
}

// UnmarshalJSON is a helper function to unmarshal Actions Row.
func (r *ActionsRow) UnmarshalJSON(data []byte) error {
	var v struct {
		RawComponents []unmarshalableMessageComponent `json:"components"`
	}
	err := json.Unmarshal(data, &v)
	if err != nil {
		return err
	}
	r.Components = make([]InteractiveComponent, len(v.RawComponents))
	for i, v := range v.RawComponents {
		var ok bool
		comp := v.MessageComponent
		r.Components[i], ok = comp.(InteractiveComponent)
		if !ok {
			return errors.New("non interactive component passed to actions row")
		}
	}

	return err
}

// Type is a method to get the type of a component.
func (r ActionsRow) Type() ComponentType {
	return ActionsRowComponent
}

// IsTopLevel is a method to assert the component as top level.
func (ActionsRow) IsTopLevel() bool {
	return true
}

// IsModalSupported is a method to assert the component as modal supported.
func (ActionsRow) IsModalSupported() bool {
	return false
}

// ButtonStyle is style of button.
type ButtonStyle uint

// Button styles.
const (
	// PrimaryButton is a button with blurple color.
	PrimaryButton ButtonStyle = 1
	// SecondaryButton is a button with grey color.
	SecondaryButton ButtonStyle = 2
	// SuccessButton is a button with green color.
	SuccessButton ButtonStyle = 3
	// DangerButton is a button with red color.
	DangerButton ButtonStyle = 4
	// LinkButton is a special type of button which navigates to a URL. Has grey color.
	LinkButton ButtonStyle = 5
)

// ComponentEmoji represents button emoji, if it does have one.
type ComponentEmoji struct {
	Name     string `json:"name,omitempty"`
	ID       int64  `json:"id,string,omitempty"`
	Animated bool   `json:"animated,omitempty"`
}

// Button represents button component.
type Button struct {
	Label    string          `json:"label"`
	Style    ButtonStyle     `json:"style"`
	Disabled bool            `json:"disabled"`
	Emoji    *ComponentEmoji `json:"emoji,omitempty"`

	// NOTE: Only button with LinkButton style can have link. Also, URL is mutually exclusive with CustomID.
	URL      string `json:"url,omitempty"`
	CustomID string `json:"custom_id,omitempty"`
}

// MarshalJSON is a method for marshaling Button to a JSON object.
func (b Button) MarshalJSON() ([]byte, error) {
	type button Button

	if b.Style == 0 {
		b.Style = PrimaryButton
	}

	return json.Marshal(struct {
		button
		Type ComponentType `json:"type"`
	}{
		button: button(b),
		Type:   b.Type(),
	})
}

// Type is a method to get the type of a component.
func (Button) Type() ComponentType {
	return ButtonComponent
}

// IsInteractive is a method to assert the component as interactive.
func (Button) IsInteractive() bool {
	return true
}

func (Button) IsAllowedInLabel() bool {
	return false
}

// IsAccessory is a method to assert the component as an accessory.
func (Button) IsAccessory() bool {
	return true
}

// SelectMenuOption represents an option for a select menu.
type SelectMenuOption struct {
	Label       string          `json:"label,omitempty"`
	Value       string          `json:"value"`
	Description string          `json:"description"`
	Emoji       *ComponentEmoji `json:"emoji,omitempty"`
	// Determines whenever option is selected by default or not.
	Default bool `json:"default"`
}

// SelectMenuDefaultValueType represents the type of an entity selected by default in auto-populated select menus.
type SelectMenuDefaultValueType string

// SelectMenuDefaultValue types.
const (
	SelectMenuDefaultValueUser    SelectMenuDefaultValueType = "user"
	SelectMenuDefaultValueRole    SelectMenuDefaultValueType = "role"
	SelectMenuDefaultValueChannel SelectMenuDefaultValueType = "channel"
)

// SelectMenuDefaultValue represents an entity selected by default in auto-populated select menus.
type SelectMenuDefaultValue struct {
	// ID of the entity.
	ID string `json:"id"`
	// Type of the entity.
	Type SelectMenuDefaultValueType `json:"type"`
}

// SelectMenuType represents select menu type.
type SelectMenuType ComponentType

// SelectMenu types.
const (
	StringSelectMenu      = SelectMenuType(SelectMenuComponent)
	UserSelectMenu        = SelectMenuType(UserSelectMenuComponent)
	RoleSelectMenu        = SelectMenuType(RoleSelectMenuComponent)
	MentionableSelectMenu = SelectMenuType(MentionableSelectMenuComponent)
	ChannelSelectMenu     = SelectMenuType(ChannelSelectMenuComponent)
)

// SelectMenu represents select menu component.
type SelectMenu struct {
	// Type of the select menu.
	MenuType SelectMenuType `json:"type,omitempty"`
	// CustomID is a developer-defined identifier for the select menu.
	CustomID string `json:"custom_id,omitempty"`
	// The text which will be shown in the menu if there's no default options or all options was deselected and component was closed.
	Placeholder string `json:"placeholder"`
	// This value determines the minimal amount of selected items in the menu.
	MinValues *int `json:"min_values,omitempty"`
	// This value determines the maximal amount of selected items in the menu.
	// If MaxValues or MinValues are greater than one then the user can select multiple items in the component.
	MaxValues int `json:"max_values,omitempty"`
	// List of default values for auto-populated select menus.
	// NOTE: Number of entries should be in the range defined by MinValues and MaxValues.
	DefaultValues []SelectMenuDefaultValue `json:"default_values,omitempty"`

	// Values is a list of values selected by the user, only filled when the select menu is submitted.
	Values []string `json:"values,omitempty"`

	Options  []SelectMenuOption `json:"options,omitempty"`
	Disabled bool               `json:"disabled"`
	Required bool               `json:"required"`

	// NOTE: Can only be used in SelectMenu with Channel menu type.
	ChannelTypes []ChannelType `json:"channel_types,omitempty"`
}

// Type is a method to get the type of a component.
func (s SelectMenu) Type() ComponentType {
	if s.MenuType != 0 {
		return ComponentType(s.MenuType)
	}
	return SelectMenuComponent
}

func (SelectMenu) IsAllowedInLabel() bool {
	return true
}

// MarshalJSON is a method for marshaling SelectMenu to a JSON object.
func (s SelectMenu) MarshalJSON() ([]byte, error) {
	type selectMenu SelectMenu

	return json.Marshal(struct {
		selectMenu
		Type ComponentType `json:"type"`
	}{
		selectMenu: selectMenu(s),
		Type:       s.Type(),
	})
}

// IsInteractive is a method to assert the component as interactive.
func (SelectMenu) IsInteractive() bool {
	return true
}

// TextInput represents text input component.
type TextInput struct {
	CustomID    string         `json:"custom_id"`
	Label       string         `json:"label,omitempty"`
	Style       TextInputStyle `json:"style"`
	Placeholder string         `json:"placeholder,omitempty"`
	Value       string         `json:"value,omitempty"`
	Required    bool           `json:"required"`
	MinLength   int            `json:"min_length,omitempty"`
	MaxLength   int            `json:"max_length,omitempty"`
}

func NewShortTextInput() TextInput {
	return TextInput{
		Style: TextInputShort,
	}
}

// Type is a method to get the type of a component.
func (TextInput) Type() ComponentType {
	return TextInputComponent
}

func (TextInput) IsAllowedInLabel() bool {
	return true
}

// MarshalJSON is a method for marshaling TextInput to a JSON object.
func (m TextInput) MarshalJSON() ([]byte, error) {
	type inputText TextInput

	return json.Marshal(struct {
		inputText
		Type ComponentType `json:"type"`
	}{
		inputText: inputText(m),
		Type:      m.Type(),
	})
}

// TextInputStyle is style of text in TextInput component.
type TextInputStyle uint

// Text styles
const (
	TextInputShort     TextInputStyle = 1
	TextInputParagraph TextInputStyle = 2
)

// IsInteractive is a method to assert the component as interactive.
func (TextInput) IsInteractive() bool {
	return true
}

// SectionComponentPart is an interface for message components which can be used as a component in sections.
type SectionComponentPart interface {
	MessageComponent
	IsSectionComponent() bool
}

// AccessoryComponent is an interface for message components which can be used as an accessory in sections.
type AccessoryComponent interface {
	MessageComponent
	IsAccessory() bool
}

// Section is a top-level layout component that allows you to join text contextually with an accessory.
type Section struct {
	ID         int                    `json:"id,omitempty"`
	Components []SectionComponentPart `json:"components"`
	Accessory  AccessoryComponent     `json:"accessory"`
}

// MarshalJSON is a method for marshaling Section to a JSON object.
func (s Section) MarshalJSON() ([]byte, error) {
	type section Section

	return json.Marshal(struct {
		section
		Type ComponentType `json:"type"`
	}{
		section: section(s),
		Type:    s.Type(),
	})
}

// UnmarshalJSON is a helper function to unmarshal Section.
func (s *Section) UnmarshalJSON(data []byte) error {
	var v struct {
		RawComponents []unmarshalableMessageComponent `json:"components"`
		RawAccessory  *unmarshalableMessageComponent  `json:"accessory"`
	}
	err := json.Unmarshal(data, &v)
	if err != nil {
		return err
	}
	var ok bool
	s.Components = make([]SectionComponentPart, len(v.RawComponents))
	for i, v := range v.RawComponents {
		comp := v.MessageComponent
		s.Components[i], ok = comp.(SectionComponentPart)
		if !ok {
			return errors.New("non text display passed to section component")
		}
	}
	if v.RawAccessory == nil {
		return errors.New("missing accessory component in section")
	}

	accessory := v.RawAccessory.MessageComponent
	s.Accessory, ok = accessory.(AccessoryComponent)
	if !ok {
		return errors.New("non accessory component passed to section component")
	}

	return err
}

// Type is a method to get the type of a component.
func (s Section) Type() ComponentType {
	return SectionComponent
}

// IsTopLevel is a method to assert the component as top level.
func (Section) IsTopLevel() bool {
	return true
}

func (Section) IsModalSupported() bool {
	return false
}

func GetTextDisplayContent(component TopLevelComponent) (contents []string) {
	switch typed := component.(type) {
	case *Section:
		return GetTextDisplayContent(*typed)
	case *Container:
		return GetTextDisplayContent(*typed)
	case *TextDisplay:
		return GetTextDisplayContent(*typed)
	case *Collapsible:
		return GetTextDisplayContent(*typed)
	case Collapsible:
		for _, item := range typed.Items {
			for _, c := range item.Components {
				contents = append(contents, GetTextDisplayContent(c)...)
			}
		}
	case Section:
		for _, c := range typed.Components {
			comp, ok := c.(TopLevelComponent)
			if ok {
				contents = append(contents, GetTextDisplayContent(comp)...)
			}
		}
	case Container:
		for _, c := range typed.Components {
			contents = append(contents, GetTextDisplayContent(c)...)
		}
	case TextDisplay:
		contents = append(contents, typed.Content)
	}

	return
}

// Label is a top-level layout component.
// Labels wrap modal components with text as a label and optional description.
type Label struct {
	// Unique identifier for the component; auto populated through increment if not provided.
	ID          int                  `json:"id,omitempty"`
	Label       string               `json:"label"`
	Description string               `json:"description,omitempty"`
	Component   InteractiveComponent `json:"component"`
}

// Type is a method to get the type of a component.

func (Label) Type() ComponentType {
	return LabelComponent
}

// UnmarshalJSON is a method for unmarshaling Label from JSON

func (l *Label) UnmarshalJSON(data []byte) error {
	type label Label
	var v struct {
		label
		RawComponent unmarshalableMessageComponent `json:"component"`
	}

	err := json.Unmarshal(data, &v)
	if err != nil {
		return err
	}

	*l = Label(v.label)
	comp, ok := v.RawComponent.MessageComponent.(InteractiveComponent)
	if !ok {
		return errors.New("non interactive component passed to label")
	}
	l.Component = comp
	return nil
}

// MarshalJSON is a method for marshaling Label to a JSON object.
func (l Label) MarshalJSON() ([]byte, error) {
	type label Label

	return json.Marshal(struct {
		label
		Type ComponentType `json:"type"`
	}{
		label: label(l),
		Type:  l.Type(),
	})
}

func (Label) IsTopLevel() bool {
	return true
}

func (Label) IsModalSupported() bool {
	return true
}

// TextDisplay represents text display component.
type TextDisplay struct {
	ID      int    `json:"id,omitempty"`
	Content string `json:"content"`
}

// MarshalJSON is a method for marshaling TextDisplay to a JSON object.
func (d TextDisplay) MarshalJSON() ([]byte, error) {
	type textDisplay TextDisplay

	return json.Marshal(struct {
		textDisplay
		Type ComponentType `json:"type"`
	}{
		textDisplay: textDisplay(d),
		Type:        d.Type(),
	})
}

// Type is a method to get the type of a component.
func (TextDisplay) Type() ComponentType {
	return TextDisplayComponent
}

func (TextDisplay) IsModalSupported() bool {
	return true
}

// IsTopLevel is a method to assert the component as top level.
func (TextDisplay) IsTopLevel() bool {
	return true
}

// IsSectionComponent is a method to assert the component as a section component.
func (TextDisplay) IsSectionComponent() bool {
	return true
}

type UnfurledMediaItem struct {
	URL         string `json:"url"`                    // Supports arbitrary urls and attachment://<filename> references
	ProxyURL    string `json:"proxy_url,omitempty"`    // The proxied url of the media item. This field is ignored and provided by the API as part of the response
	Height      int    `json:"height,omitempty"`       // The height of the media item. This field is ignored and provided by the API as part of the response
	Width       int    `json:"width,omitempty"`        // The width of the media item. This field is ignored and provided by the API as part of the response
	ContentType string `json:"content_type,omitempty"` // The media type of the content. This field is ignored and provided by the API as part of the response

	ContentScanMetadata *ContentScanMetadata `json:"content_scan_metadata,omitempty"` // Results of Discord's content scanning, provided by the API as part of the response
}

// ContentScanMetadata is the result of Discord's content scanning of a media item, it can be added in a message update after the message was sent
type ContentScanMetadata struct {
	Flags ContentScanFlags `json:"flags"`
}

type ContentScanFlags int

const (
	ContentScanFlagIsExplicitContent ContentScanFlags = 1 << 0
	ContentScanFlagIsGoreContent     ContentScanFlags = 1 << 1
	ContentScanFlagIsSelfHarmContent ContentScanFlags = 1 << 2
)

// ThumbnailSize is the display size of a thumbnail, responsive sizes shrink when the message has less room.
type ThumbnailSize int

const (
	ThumbnailSizeLargeResponsive  ThumbnailSize = 0
	ThumbnailSizeLarge            ThumbnailSize = 1
	ThumbnailSizeMediumResponsive ThumbnailSize = 2
	ThumbnailSizeMedium           ThumbnailSize = 3
	ThumbnailSizeSmall            ThumbnailSize = 4
)

// Thumbnail represents thumbnail component.
type Thumbnail struct {
	ID          int               `json:"id,omitempty"`
	Media       UnfurledMediaItem `json:"media"`
	Description string            `json:"description,omitempty"`
	Spoiler     bool              `json:"spoiler,omitempty"`
	Size        ThumbnailSize     `json:"size,omitempty"`
}

// MarshalJSON is a method for marshaling Thumbnail to a JSON object.
func (t Thumbnail) MarshalJSON() ([]byte, error) {
	type thumbnail Thumbnail

	return json.Marshal(struct {
		thumbnail
		Type ComponentType `json:"type"`
	}{
		thumbnail: thumbnail(t),
		Type:      t.Type(),
	})
}

// Type is a method to get the type of a component.
func (Thumbnail) Type() ComponentType {
	return ThumbnailComponent
}

// IsAccessory is a method to assert the component as an accessory.
func (Thumbnail) IsAccessory() bool {
	return true
}

type MediaGalleryItem struct {
	Media       UnfurledMediaItem `json:"media"`
	Description string            `json:"description,omitempty"`
	Spoiler     bool              `json:"spoiler,omitempty"`
}

// MediaGallery represents media gallery component.
type MediaGallery struct {
	ID    int                `json:"id,omitempty"`
	Items []MediaGalleryItem `json:"items"`
}

// MarshalJSON is a method for marshaling MediaGallery to a JSON object.
func (t MediaGallery) MarshalJSON() ([]byte, error) {
	type mediaGallery MediaGallery

	return json.Marshal(struct {
		mediaGallery
		Type ComponentType `json:"type"`
	}{
		mediaGallery: mediaGallery(t),
		Type:         t.Type(),
	})
}

// Type is a method to get the type of a component.
func (MediaGallery) Type() ComponentType {
	return MediaGalleryComponent
}

// IsTopLevel is a method to assert the component as top level.
func (MediaGallery) IsTopLevel() bool {
	return true
}

func (MediaGallery) IsModalSupported() bool {
	return false
}

// ComponentFile represents file component.
type ComponentFile struct {
	ID      int               `json:"id,omitempty"`
	File    UnfurledMediaItem `json:"file"`
	Spoiler bool              `json:"spoiler,omitempty"`
}

// MarshalJSON is a method for marshaling ComponentFile to a JSON object.
func (t ComponentFile) MarshalJSON() ([]byte, error) {
	type file ComponentFile

	return json.Marshal(struct {
		file
		Type ComponentType `json:"type"`
	}{
		file: file(t),
		Type: t.Type(),
	})
}

// Type is a method to get the type of a component.
func (ComponentFile) Type() ComponentType {
	return FileComponent
}

// IsTopLevel is a method to assert the component as top level.
func (ComponentFile) IsTopLevel() bool {
	return true
}

func (ComponentFile) IsModalSupported() bool {
	return false
}

// SeparatorSpacing is the size of padding in a separator
type SeparatorSpacing int

const (
	SeparatorSpacingSmall SeparatorSpacing = 1
	SeparatorSpacingLarge SeparatorSpacing = 2
)

// Separator represents separator component.
type Separator struct {
	ID      int              `json:"id,omitempty"`
	Divider *bool            `json:"divider,omitempty"`
	Spacing SeparatorSpacing `json:"spacing,omitempty"`
}

// MarshalJSON is a method for marshaling Separator to a JSON object.
func (t Separator) MarshalJSON() ([]byte, error) {
	type separator Separator

	return json.Marshal(struct {
		separator
		Type ComponentType `json:"type"`
	}{
		separator: separator(t),
		Type:      t.Type(),
	})
}

// Type is a method to get the type of a component.
func (Separator) Type() ComponentType {
	return SeparatorComponent
}

// IsTopLevel is a method to assert the component as top level.
func (Separator) IsTopLevel() bool {
	return true
}

func (Separator) IsModalSupported() bool {
	return false
}

// Container is a top-level layout component that allows you to join text contextually with an accessory.
type Container struct {
	ID          int                 `json:"id,omitempty"`
	Components  []TopLevelComponent `json:"components"`
	AccentColor int                 `json:"accent_color,omitempty"`
	Spoiler     bool                `json:"spoiler,omitempty"`
}

// MarshalJSON is a method for marshaling Container to a JSON object.
func (s Container) MarshalJSON() ([]byte, error) {
	type section Container

	return json.Marshal(struct {
		section
		Type ComponentType `json:"type"`
	}{
		section: section(s),
		Type:    s.Type(),
	})
}

// UnmarshalJSON is a helper function to unmarshal Container.
func (c *Container) UnmarshalJSON(data []byte) error {
	type container Container
	var v struct {
		container
		RawComponents []unmarshalableMessageComponent `json:"components"`
	}

	err := json.Unmarshal(data, &v)
	if err != nil {
		return err
	}

	var ok bool
	*c = Container(v.container)
	c.Components = make([]TopLevelComponent, len(v.RawComponents))

	for i, v := range v.RawComponents {
		comp := v.MessageComponent
		c.Components[i], ok = comp.(TopLevelComponent)
		if !ok {
			return errors.New("non top level component passed to container component unmarshaller")
		}
	}

	return err
}

// Type is a method to get the type of a component.
func (c Container) Type() ComponentType {
	return ContainerComponent
}

// IsTopLevel is a method to assert the component as top level.
func (Container) IsTopLevel() bool {
	return true
}

func (Container) IsModalSupported() bool {
	return false
}

type RadioGroupOption struct {
	Value       string `json:"value"`
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
	Default     bool   `json:"default,omitempty"`
}

type RadioGroup struct {
	ID       int                `json:"id,omitempty"`
	CustomID string             `json:"custom_id"`
	Options  []RadioGroupOption `json:"options"`
	Required *bool              `json:"required,omitempty"`
	Value    string             `json:"value,omitempty"`
}

// MarshalJSON is a method for marshaling RadioGroupActionComponent to a JSON object.
func (t RadioGroup) MarshalJSON() ([]byte, error) {
	type radioGroup RadioGroup
	var truth = true
	if t.Required == nil {
		t.Required = &truth
	}

	return json.Marshal(struct {
		radioGroup
		Type ComponentType `json:"type"`
	}{
		radioGroup: radioGroup(t),
		Type:       t.Type(),
	})
}

// Type is a method to get the type of a component.
func (RadioGroup) Type() ComponentType {
	return RadioGroupComponent
}

func (RadioGroup) IsInteractive() bool {
	return true
}

func (RadioGroup) IsAllowedInLabel() bool {
	return true
}

type CheckboxGroup struct {
	ID        int                   `json:"id,omitempty"`
	CustomID  string                `json:"custom_id"`
	Options   []CheckboxGroupOption `json:"options"`
	MinValues int                   `json:"min_values,omitempty"`
	MaxValues int                   `json:"max_values,omitempty"`
	Required  *bool                 `json:"required,omitempty"`
	Values    []string              `json:"values,omitempty"`
}

// MarshalJSON is a method for marshaling RadioGroupActionComponent to a JSON object.
func (t CheckboxGroup) MarshalJSON() ([]byte, error) {
	type checkboxGroup CheckboxGroup

	var truth = true
	if t.Required == nil {
		t.Required = &truth
	}

	return json.Marshal(struct {
		checkboxGroup
		Type ComponentType `json:"type"`
	}{
		checkboxGroup: checkboxGroup(t),
		Type:          t.Type(),
	})
}

// Type is a method to get the type of a component.
func (CheckboxGroup) Type() ComponentType {
	return CheckboxGroupComponent
}

func (CheckboxGroup) IsInteractive() bool {
	return true
}

func (CheckboxGroup) IsAllowedInLabel() bool {
	return true
}

type CheckboxGroupOption struct {
	Value       string `json:"value"`
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
	Default     bool   `json:"default,omitempty"`
}

type Checkbox struct {
	ID       int    `json:"id,omitempty"`
	CustomID string `json:"custom_id"`
	Default  bool   `json:"default,omitempty"`
	Value    bool   `json:"value,omitempty"`
}

// MarshalJSON is a method for marshaling RadioGroupActionComponent to a JSON object.
func (t Checkbox) MarshalJSON() ([]byte, error) {
	type checkbox Checkbox

	return json.Marshal(struct {
		checkbox
		Type ComponentType `json:"type"`
	}{
		checkbox: checkbox(t),
		Type:     t.Type(),
	})
}

// Type is a method to get the type of a component.
func (Checkbox) Type() ComponentType {
	return CheckboxComponent
}

func (Checkbox) IsInteractive() bool {
	return true
}

func (Checkbox) IsAllowedInLabel() bool {
	return true
}

// CollapsibleItem is one expandable entry of a Collapsible.
type CollapsibleItem struct {
	Label       string              `json:"label"`
	Description string              `json:"description,omitempty"`
	Expanded    bool                `json:"expanded,omitempty"`
	Components  []TopLevelComponent `json:"components"`
}

// UnmarshalJSON is a helper function to unmarshal CollapsibleItem.
func (i *CollapsibleItem) UnmarshalJSON(data []byte) error {
	type collapsibleItem CollapsibleItem
	var v struct {
		collapsibleItem
		RawComponents []unmarshalableMessageComponent `json:"components"`
	}

	if err := json.Unmarshal(data, &v); err != nil {
		return err
	}

	*i = CollapsibleItem(v.collapsibleItem)
	i.Components = make([]TopLevelComponent, len(v.RawComponents))
	for idx, raw := range v.RawComponents {
		comp, ok := raw.MessageComponent.(TopLevelComponent)
		if !ok {
			return errors.New("non top level component passed to collapsible item")
		}
		i.Components[idx] = comp
	}
	return nil
}

// Collapsible is a layout component grouping components into items that users can expand and collapse.
type Collapsible struct {
	ID    int               `json:"id,omitempty"`
	Items []CollapsibleItem `json:"items"`
}

// MarshalJSON is a method for marshaling Collapsible to a JSON object.
func (c Collapsible) MarshalJSON() ([]byte, error) {
	type collapsible Collapsible

	return json.Marshal(struct {
		collapsible
		Type ComponentType `json:"type"`
	}{
		collapsible: collapsible(c),
		Type:        c.Type(),
	})
}

// Type is a method to get the type of a component.
func (Collapsible) Type() ComponentType {
	return CollapsibleComponent
}

// IsTopLevel is a method to assert the component as top level.
func (Collapsible) IsTopLevel() bool {
	return true
}

func (Collapsible) IsModalSupported() bool {
	return false
}

// MenuActionItemStyle is the style of a menu action item.
type MenuActionItemStyle uint

const (
	MenuActionItemStyleDefault MenuActionItemStyle = 1
	MenuActionItemStyleDanger  MenuActionItemStyle = 2
	// MenuActionItemStyleLink items navigate to URL and send no interaction.
	MenuActionItemStyleLink MenuActionItemStyle = 3
)

// MenuActionItem is a single action of an OverflowMenu.
type MenuActionItem struct {
	ID          int                 `json:"id,omitempty"`
	CustomID    string              `json:"custom_id,omitempty"`
	Label       string              `json:"label"`
	Style       MenuActionItemStyle `json:"style,omitempty"`
	Description string              `json:"description,omitempty"`
	URL         string              `json:"url,omitempty"`
	Emoji       *ComponentEmoji     `json:"emoji,omitempty"`
	Disabled    bool                `json:"disabled,omitempty"`
}

// MarshalJSON is a method for marshaling MenuActionItem to a JSON object.
func (m MenuActionItem) MarshalJSON() ([]byte, error) {
	type menuActionItem MenuActionItem

	return json.Marshal(struct {
		menuActionItem
		Type ComponentType `json:"type"`
	}{
		menuActionItem: menuActionItem(m),
		Type:           m.Type(),
	})
}

// Type is a method to get the type of a component.
func (MenuActionItem) Type() ComponentType {
	return MenuActionItemComponent
}

// OverflowMenuGroup is a group of menu action items with an optional header.
type OverflowMenuGroup struct {
	Label      string           `json:"label,omitempty"`
	Components []MenuActionItem `json:"components"`
}

// OverflowMenu is displayed as a button that opens a menu of action items.
type OverflowMenu struct {
	ID     int                 `json:"id,omitempty"`
	Groups []OverflowMenuGroup `json:"groups"`
}

// MarshalJSON is a method for marshaling OverflowMenu to a JSON object.
func (o OverflowMenu) MarshalJSON() ([]byte, error) {
	type overflowMenu OverflowMenu

	return json.Marshal(struct {
		overflowMenu
		Type ComponentType `json:"type"`
	}{
		overflowMenu: overflowMenu(o),
		Type:         o.Type(),
	})
}

// Type is a method to get the type of a component.
func (OverflowMenu) Type() ComponentType {
	return OverflowMenuComponent
}

// IsInteractive is a method to assert the component as interactive.
func (OverflowMenu) IsInteractive() bool {
	return true
}

func (OverflowMenu) IsAllowedInLabel() bool {
	return false
}

// IsAccessory is a method to assert the component as an accessory.
func (OverflowMenu) IsAccessory() bool {
	return true
}

// ColorPicker is a modal input for choosing an RGB color.
type ColorPicker struct {
	ID       int    `json:"id,omitempty"`
	CustomID string `json:"custom_id"`
	Required *bool  `json:"required,omitempty"`
	Default  *int   `json:"default,omitempty"`
	// Value is only filled on modal submit, nil when the picker is optional and left empty.
	Value *int `json:"value,omitempty"`
}

// MarshalJSON is a method for marshaling ColorPicker to a JSON object.
func (c ColorPicker) MarshalJSON() ([]byte, error) {
	type colorPicker ColorPicker

	return json.Marshal(struct {
		colorPicker
		Type ComponentType `json:"type"`
	}{
		colorPicker: colorPicker(c),
		Type:        c.Type(),
	})
}

// Type is a method to get the type of a component.
func (ColorPicker) Type() ComponentType {
	return ColorPickerComponent
}

func (ColorPicker) IsInteractive() bool {
	return true
}

func (ColorPicker) IsAllowedInLabel() bool {
	return true
}
