package templates

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"time"

	"slices"

	"emperror.dev/errors"
	"github.com/botlabs-gg/yagpdb/v2/common"
	"github.com/botlabs-gg/yagpdb/v2/lib/discordgo"
)

func CreateComponent(expectedType discordgo.ComponentType, values ...any) (discordgo.MessageComponent, error) {
	if len(values) < 1 && expectedType != discordgo.ActionsRowComponent {
		return discordgo.ActionsRow{}, errors.New("no values passed to component builder")
	}

	var m map[string]any
	switch t := values[0].(type) {
	case SDict:
		m = t
	case *SDict:
		m = *t
	case map[string]any:
		m = t
	default:
		dict, err := StringKeyDictionary(values...)
		if err != nil {
			return nil, err
		}
		m = dict
	}

	if exceedsSerializedSize(sizeModeEncode, MaxStringLength, m) {
		return nil, ErrValueTooLarge
	}

	encoded, err := json.Marshal(m)
	if err != nil {
		return nil, err
	}

	var component discordgo.MessageComponent
	switch expectedType {
	case discordgo.ActionsRowComponent:
		component = discordgo.ActionsRow{}
	case discordgo.ButtonComponent:
		var comp discordgo.Button
		err = json.Unmarshal(encoded, &comp)
		component = comp
	case discordgo.SelectMenuComponent:
		var comp discordgo.SelectMenu
		err = json.Unmarshal(encoded, &comp)
		component = comp
	case discordgo.TextInputComponent:
		comp := discordgo.NewShortTextInput()
		err = json.Unmarshal(encoded, &comp)
		component = comp
	case discordgo.UserSelectMenuComponent:
		comp := discordgo.SelectMenu{MenuType: discordgo.UserSelectMenu}
		err = json.Unmarshal(encoded, &comp)
		component = comp
	case discordgo.RoleSelectMenuComponent:
		comp := discordgo.SelectMenu{MenuType: discordgo.RoleSelectMenu}
		err = json.Unmarshal(encoded, &comp)
		component = comp
	case discordgo.MentionableSelectMenuComponent:
		comp := discordgo.SelectMenu{MenuType: discordgo.MentionableSelectMenu}
		err = json.Unmarshal(encoded, &comp)
		component = comp
	case discordgo.ChannelSelectMenuComponent:
		comp := discordgo.SelectMenu{MenuType: discordgo.ChannelSelectMenu}
		err = json.Unmarshal(encoded, &comp)
		component = comp
	case discordgo.SectionComponent:
		comp := discordgo.Section{}
		err = json.Unmarshal(encoded, &comp)
		component = comp
	case discordgo.TextDisplayComponent:
		comp := discordgo.TextDisplay{}
		err = json.Unmarshal(encoded, &comp)
		component = comp
	case discordgo.ThumbnailComponent:
		comp := discordgo.Thumbnail{}
		err = json.Unmarshal(encoded, &comp)
		component = comp
	case discordgo.MediaGalleryComponent:
		comp := discordgo.MediaGallery{}
		err = json.Unmarshal(encoded, &comp)
		component = comp
	case discordgo.FileComponent:
		comp := discordgo.ComponentFile{}
		err = json.Unmarshal(encoded, &comp)
		component = comp
	case discordgo.SeparatorComponent:
		comp := discordgo.Separator{}
		err = json.Unmarshal(encoded, &comp)
		component = comp
	case discordgo.ContainerComponent:
		comp := discordgo.Container{}
		err = json.Unmarshal(encoded, &comp)
		component = comp
	case discordgo.LabelComponent:
		comp := discordgo.Label{}
		err = json.Unmarshal(encoded, &comp)
		component = comp
	case discordgo.CheckboxGroupComponent:
		comp := discordgo.CheckboxGroup{}
		err = json.Unmarshal(encoded, &comp)
		component = comp
	case discordgo.CheckboxComponent:
		comp := discordgo.Checkbox{}
		err = json.Unmarshal(encoded, &comp)
		component = comp
	case discordgo.RadioGroupComponent:
		comp := discordgo.RadioGroup{}
		err = json.Unmarshal(encoded, &comp)
		component = comp
	case discordgo.MenuActionItemComponent:
		comp := discordgo.MenuActionItem{}
		err = json.Unmarshal(encoded, &comp)
		component = comp
	}

	if err != nil {
		return nil, err
	}

	return component, nil
}

func CreateLabel(values ...any) (*discordgo.Label, error) {
	var messageSdict map[string]any
	switch t := values[0].(type) {
	case SDict:
		messageSdict = t
	case *SDict:
		messageSdict = *t
	case map[string]any:
		messageSdict = t
	case *discordgo.Label:
		return t, nil
	default:
		dict, err := StringKeyDictionary(values...)
		if err != nil {
			return nil, err
		}
		messageSdict = dict
	}

	convertedLabel := make(map[string]any)
	for k, v := range messageSdict {
		switch strings.ToLower(k) {
		case "custom_id":
			c, err := validateCustomID(ToString(v), nil)
			if err != nil {
				return nil, err
			}
			convertedLabel[k] = c
		case "label":
			convertedLabel[k] = v
		case "description":
			convertedLabel[k] = v
		case "component":
			if c, ok := v.(discordgo.InteractiveComponent); ok && c.IsAllowedInLabel() {
				convertedLabel[k] = c
			} else {
				return nil, errors.New("unsupported component in label")
			}
		}
	}

	l, err := CreateComponent(discordgo.LabelComponent, convertedLabel)
	if err != nil {
		return nil, err
	}
	label := l.(discordgo.Label)
	return &label, nil
}

func CreateButton(values ...any) (*discordgo.Button, error) {
	var messageSdict map[string]any
	switch t := values[0].(type) {
	case SDict:
		messageSdict = t
	case *SDict:
		messageSdict = *t
	case map[string]any:
		messageSdict = t
	case *discordgo.Button:
		return t, nil
	default:
		dict, err := StringKeyDictionary(values...)
		if err != nil {
			return nil, err
		}
		messageSdict = dict
	}

	convertedButton := make(map[string]any)
	for k, v := range messageSdict {
		switch strings.ToLower(k) {
		case "style":
			var val string
			switch typed := v.(type) {
			case string:
				val = typed
			case discordgo.ButtonStyle:
				val = strconv.Itoa(int(typed))
			case *discordgo.ButtonStyle:
				val = strconv.Itoa(int(*typed))
			default:
				num := tmplToInt(typed)
				if num < 1 || num > 5 {
					return nil, errors.New("invalid button style")
				}
				val = strconv.Itoa(num)
			}

			switch strings.ToLower(val) {
			case "primary", "blue", "purple", "blurple", "1":
				convertedButton["style"] = discordgo.PrimaryButton
			case "secondary", "grey", "2":
				convertedButton["style"] = discordgo.SecondaryButton
			case "success", "green", "3":
				convertedButton["style"] = discordgo.SuccessButton
			case "danger", "destructive", "red", "4":
				convertedButton["style"] = discordgo.DangerButton
			case "link", "url", "5":
				convertedButton["style"] = discordgo.LinkButton
			default:
				return nil, errors.New("invalid button style")
			}
		case "link":
			// discord made a button style named "link" but it needs a "url"
			// not a "link" field. this makes it a bit more user friendly
			convertedButton["url"] = v
		default:
			convertedButton[k] = v
		}
	}

	var button discordgo.Button
	b, err := CreateComponent(discordgo.ButtonComponent, convertedButton)
	if err == nil {
		button = b.(discordgo.Button)
		// validation
		if button.Style == discordgo.LinkButton && button.URL == "" {
			return nil, errors.New("a url field is required for a link button")
		}
		if button.Label == "" && button.Emoji == nil {
			return nil, errors.New("button must have a label or emoji")
		}
	}
	return &button, err
}

func CreateSelectMenu(values ...any) (*discordgo.SelectMenu, error) {
	var messageSdict map[string]any
	switch t := values[0].(type) {
	case SDict:
		messageSdict = t
	case *SDict:
		messageSdict = *t
	case map[string]any:
		messageSdict = t
	case *discordgo.SelectMenu:
		return t, nil
	default:
		dict, err := StringKeyDictionary(values...)
		if err != nil {
			return nil, err
		}
		messageSdict = dict
	}

	menuType := discordgo.SelectMenuComponent

	convertedMenu := make(map[string]any)
	for k, v := range messageSdict {
		switch strings.ToLower(k) {
		case "type":
			val, ok := v.(string)
			if !ok {
				return nil, errors.New("invalid select menu type")
			}
			switch strings.ToLower(val) {
			case "string", "text":
			case "user":
				menuType = discordgo.UserSelectMenuComponent
			case "role":
				menuType = discordgo.RoleSelectMenuComponent
			case "mentionable":
				menuType = discordgo.MentionableSelectMenuComponent
			case "channel":
				menuType = discordgo.ChannelSelectMenuComponent
			default:
				return nil, errors.New("invalid select menu type")
			}
		default:
			convertedMenu[k] = v
		}
	}

	var menu discordgo.SelectMenu
	m, err := CreateComponent(menuType, convertedMenu)
	if err == nil {
		menu = m.(discordgo.SelectMenu)

		// validation
		if menu.MenuType == discordgo.StringSelectMenu && len(menu.Options) < 1 || len(menu.Options) > 25 {
			return nil, errors.New("invalid number of menu options in select menu, must have between 1 and 25")
		}
		if menu.MinValues != nil {
			if *menu.MinValues < 0 || *menu.MinValues > 25 {
				return nil, errors.New("invalid min values in select menu, must be between 0 and 25")
			}
		}
		if menu.MaxValues > 25 {
			return nil, errors.New("invalid max values in select menu, max 25")
		}
		checked := []string{}
		for _, o := range menu.Options {
			if in(checked, o.Value) {
				return nil, errors.New("select menu options must have unique values")
			}
			checked = append(checked, o.Value)
		}
	}
	return &menu, err
}

func createThumbnail(values ...any) (discordgo.Thumbnail, error) {
	thumb := discordgo.Thumbnail{}
	var messageSdict map[string]any
	switch t := values[0].(type) {
	case SDict:
		messageSdict = t
	case *SDict:
		messageSdict = *t
	case map[string]any:
		messageSdict = t
	case *discordgo.Thumbnail:
		return *t, nil
	case discordgo.Thumbnail:
		return t, nil
	default:
		dict, err := StringKeyDictionary(values...)
		if err != nil {
			return thumb, err
		}
		messageSdict = dict
	}

	convertedThumbnail := make(map[string]any)
	for k, v := range messageSdict {
		switch strings.ToLower(k) {
		case "media":
			convertedThumbnail[k] = createUnfurledMedia(v)
		case "size":
			size, err := parseThumbnailSize(v)
			if err != nil {
				return thumb, err
			}
			convertedThumbnail[k] = size
		default:
			convertedThumbnail[k] = v
		}
	}

	s, err := CreateComponent(discordgo.ThumbnailComponent, convertedThumbnail)
	if err == nil {
		thumb = s.(discordgo.Thumbnail)
	}
	return thumb, err
}

func parseThumbnailSize(v any) (discordgo.ThumbnailSize, error) {
	if str, ok := v.(string); ok {
		switch strings.ToLower(strings.ReplaceAll(strings.TrimSpace(str), " ", "_")) {
		case "large_responsive", "0":
			return discordgo.ThumbnailSizeLargeResponsive, nil
		case "large", "1":
			return discordgo.ThumbnailSizeLarge, nil
		case "medium_responsive", "2":
			return discordgo.ThumbnailSizeMediumResponsive, nil
		case "medium", "3":
			return discordgo.ThumbnailSizeMedium, nil
		case "small", "4":
			return discordgo.ThumbnailSizeSmall, nil
		}
		return 0, errors.New("invalid thumbnail size")
	}

	size := tmplToInt(v)
	if size < int(discordgo.ThumbnailSizeLargeResponsive) || size > int(discordgo.ThumbnailSizeSmall) {
		return 0, errors.New("invalid thumbnail size, must be between 0 and 4")
	}
	return discordgo.ThumbnailSize(size), nil
}

func CreateSection(values ...any) (*discordgo.Section, error) {
	var messageSdict map[string]any
	switch t := values[0].(type) {
	case SDict:
		messageSdict = t
	case *SDict:
		messageSdict = *t
	case map[string]any:
		messageSdict = t
	case *discordgo.Section:
		return t, nil
	default:
		dict, err := StringKeyDictionary(values...)
		if err != nil {
			return nil, err
		}
		messageSdict = dict
	}

	convertedSection := make(map[string]any)
	for k, v := range messageSdict {
		switch strings.ToLower(k) {
		case "text":
			val, _ := indirect(reflect.ValueOf(v))
			if val.Kind() == reflect.Slice {
				textDisplays := []discordgo.SectionComponentPart{}
				for i := 0; i < val.Len(); i++ {
					display, err := CreateTextDisplay(val.Index(i).Interface())
					if err != nil {
						return nil, err
					}
					textDisplays = append(textDisplays, display)
				}
				convertedSection["components"] = textDisplays
			} else {
				display, err := CreateTextDisplay(val)
				if err != nil {
					return nil, err
				}
				convertedSection["components"] = []discordgo.SectionComponentPart{display}
			}
		case "thumbnail":
			thumb, err := createThumbnail(v)
			if err != nil {
				return nil, err
			}
			convertedSection["accessory"] = thumb
		case "button":
			button, err := CreateButton(v)
			if err != nil {
				return nil, err
			}
			convertedSection["accessory"] = button
		case "overflow_menu":
			menu, err := CreateOverflowMenu(v)
			if err != nil {
				return nil, err
			}
			convertedSection["accessory"] = menu
		default:
			convertedSection[k] = v
		}
	}

	var section discordgo.Section
	s, err := CreateComponent(discordgo.SectionComponent, convertedSection)
	if err == nil {
		section = s.(discordgo.Section)
	}
	return &section, err
}

func CreateTextDisplay(value any) (*discordgo.TextDisplay, error) {
	if display, ok := value.(*discordgo.TextDisplay); ok {
		return display, nil
	}

	var display discordgo.TextDisplay
	d, err := CreateComponent(discordgo.TextDisplayComponent, map[string]any{
		"content": ToString(value),
	})
	if err == nil {
		display = d.(discordgo.TextDisplay)
	}
	return &display, err
}

func CreateTextInput(values ...any) (*discordgo.TextInput, error) {
	var messageSdict map[string]any
	switch t := values[0].(type) {
	case SDict:
		messageSdict = t
	case *SDict:
		messageSdict = *t
	case map[string]any:
		messageSdict = t
	default:
		dict, err := StringKeyDictionary(values...)
		if err != nil {
			return nil, err
		}
		messageSdict = dict
	}

	convertedTextInput := make(map[string]any)
	for k, v := range messageSdict {
		switch strings.ToLower(k) {
		case "custom_id":
			c, err := validateCustomID(TemplateCustomIDPrefix+ToString(v), nil)
			if err != nil {
				return nil, err
			}
			convertedTextInput[k] = c
		default:
			convertedTextInput[k] = v
		}
	}

	t, err := CreateComponent(discordgo.TextInputComponent, convertedTextInput)

	var textInput discordgo.TextInput
	if err == nil {
		textInput = t.(discordgo.TextInput)
	}

	return &textInput, err
}

func createUnfurledMedia(value any) discordgo.UnfurledMediaItem {
	return discordgo.UnfurledMediaItem{
		URL: ToString(value),
	}
}

func createGalleryItem(values ...any) (item discordgo.MediaGalleryItem, err error) {
	var messageSdict map[string]any
	switch t := values[0].(type) {
	case SDict:
		messageSdict = t
	case *SDict:
		messageSdict = *t
	case map[string]any:
		messageSdict = t
	case discordgo.MediaGalleryItem:
		item = t
		return
	default:
		var dict SDict
		dict, err = StringKeyDictionary(values...)
		if err != nil {
			return
		}
		messageSdict = dict
	}

	for k, v := range messageSdict {
		switch strings.ToLower(k) {
		case "media":
			item.Media = createUnfurledMedia(v)
		case "description":
			item.Description = ToString(v)
		case "spoiler":
			if v == nil || v == false {
				continue
			}
			item.Spoiler = true
		}
	}

	return
}

func CreateGallery(values any) (*discordgo.MediaGallery, error) {
	if gallery, ok := values.(*discordgo.MediaGallery); ok {
		return gallery, nil
	}

	convertedGallery := &discordgo.MediaGallery{}
	val, _ := indirect(reflect.ValueOf(values))
	if val.Kind() == reflect.Slice {
		galleryItems := []discordgo.MediaGalleryItem{}
		for i := 0; i < val.Len(); i++ {
			item, err := createGalleryItem(val.Index(i).Interface())
			if err != nil {
				return nil, err
			}
			galleryItems = append(galleryItems, item)
		}
		convertedGallery.Items = galleryItems
	} else {
		item, err := createGalleryItem(val.Interface())
		if err != nil {
			return nil, err
		}
		convertedGallery.Items = []discordgo.MediaGalleryItem{item}
	}

	return convertedGallery, nil
}

func CreateFile(msgFiles *[]*discordgo.File, values ...any) (*discordgo.ComponentFile, error) {
	var messageSdict map[string]any
	switch t := values[0].(type) {
	case SDict:
		messageSdict = t
	case *SDict:
		messageSdict = *t
	case map[string]any:
		messageSdict = t
	case *discordgo.ComponentFile:
		return t, nil
	default:
		dict, err := StringKeyDictionary(values...)
		if err != nil {
			return nil, err
		}
		messageSdict = dict
	}

	file := &discordgo.File{
		ContentType: "text/plain",
		Name:        "attachment_" + time.Now().Format("2006-01-02_15-04-05") + ".txt",
	}
	convertedFile := make(map[string]any)
	for k, v := range messageSdict {
		switch strings.ToLower(k) {
		case "content":
			stringFile := ToString(v)
			if len(stringFile) > 100000 {
				return nil, errors.New("file length for send message builder exceeded size limit")
			}
			var buf bytes.Buffer
			buf.WriteString(stringFile)

			file.Reader = &buf
		case "name":
			// Cut the filename to a reasonable length if it's too long
			file.Name = common.CutStringShort(ToString(v), 64) + ".txt"
		default:
			convertedFile[k] = v
		}
	}

	convertedFile["file"] = createUnfurledMedia("attachment://" + file.Name)
	*msgFiles = append((*msgFiles), file)

	var cFile discordgo.ComponentFile
	f, err := CreateComponent(discordgo.FileComponent, convertedFile)
	if err == nil {
		cFile = f.(discordgo.ComponentFile)
	}
	return &cFile, err
}

func CreateSeparator(value any) *discordgo.Separator {
	if separator, ok := value.(*discordgo.Separator); ok {
		return separator
	}

	large := value
	var divider *bool
	if opts, ok := asStringMap(value); ok {
		large = opts["large"]
		if d, ok := opts["divider"].(bool); ok {
			divider = &d
		}
	}

	spacing := discordgo.SeparatorSpacingSmall
	if large != nil && large != false {
		spacing = discordgo.SeparatorSpacingLarge
	}
	return &discordgo.Separator{
		Divider: divider,
		Spacing: spacing,
	}
}

func CreateRadioGroup(values ...any) (*discordgo.RadioGroup, error) {
	var messageSdict map[string]any
	switch t := values[0].(type) {
	case SDict:
		messageSdict = t
	case *SDict:
		messageSdict = *t
	case map[string]any:
		messageSdict = t
	case *discordgo.RadioGroup:
		return t, nil
	case discordgo.RadioGroup:
		return &t, nil
	default:
		dict, err := StringKeyDictionary(values...)
		if err != nil {
			return nil, err
		}
		messageSdict = dict
	}

	var radioGroup discordgo.RadioGroup
	convertedRadioGroup := make(map[string]any)
	for k, v := range messageSdict {
		switch strings.ToLower(k) {
		case "custom_id":
			c, err := validateCustomID(TemplateCustomIDPrefix+ToString(v), nil)
			if err != nil {
				return nil, err
			}
			convertedRadioGroup[k] = c
		default:
			convertedRadioGroup[k] = v
		}
	}

	c, err := CreateComponent(discordgo.RadioGroupComponent, convertedRadioGroup)
	if err == nil {
		radioGroup = c.(discordgo.RadioGroup)
		if len(radioGroup.Options) < 2 || len(radioGroup.Options) > 10 {
			return nil, errors.New("invalid number of radiogroup options, must have between 2 and 10")
		}
	}
	return &radioGroup, err
}

func CreateCheckboxGroup(values ...any) (*discordgo.CheckboxGroup, error) {
	var messageSdict map[string]any
	switch t := values[0].(type) {
	case SDict:
		messageSdict = t
	case *SDict:
		messageSdict = *t
	case map[string]any:
		messageSdict = t
	case *discordgo.CheckboxGroup:
		return t, nil
	case discordgo.CheckboxGroup:
		return &t, nil
	default:
		dict, err := StringKeyDictionary(values...)
		if err != nil {
			return nil, err
		}
		messageSdict = dict
	}

	var checkboxGroup discordgo.CheckboxGroup
	convertedCheckboxGroup := make(map[string]any)
	for k, v := range messageSdict {
		switch strings.ToLower(k) {
		case "custom_id":
			c, err := validateCustomID(TemplateCustomIDPrefix+ToString(v), nil)
			if err != nil {
				return nil, err
			}
			convertedCheckboxGroup[k] = c
		default:
			convertedCheckboxGroup[k] = v
		}
	}

	c, err := CreateComponent(discordgo.CheckboxGroupComponent, convertedCheckboxGroup)
	if err == nil {
		checkboxGroup = c.(discordgo.CheckboxGroup)
		if len(checkboxGroup.Options) < 1 || len(checkboxGroup.Options) > 10 {
			return nil, errors.New("invalid number of checkboxgroup options, must have between 1 and 10")
		}
		if checkboxGroup.MinValues > 10 {
			return nil, errors.New("invalid min values in checkboxgroup, must be less than 10")
		}
		if checkboxGroup.MaxValues < checkboxGroup.MinValues || checkboxGroup.MaxValues > 10 {
			return nil, errors.New("invalid max values in checkboxgroup, max 10 and greater than min values")
		}
	}

	return &checkboxGroup, err
}

func CreateCheckbox(values ...any) (*discordgo.Checkbox, error) {
	var messageSdict map[string]any
	switch t := values[0].(type) {
	case SDict:
		messageSdict = t
	case *SDict:
		messageSdict = *t
	case map[string]any:
		messageSdict = t
	case *discordgo.Checkbox:
		return t, nil
	case discordgo.Checkbox:
		return &t, nil
	default:
		dict, err := StringKeyDictionary(values...)
		if err != nil {
			return nil, err
		}
		messageSdict = dict
	}

	var checkbox discordgo.Checkbox
	convertedCheckbox := make(map[string]any)
	for k, v := range messageSdict {
		switch strings.ToLower(k) {
		case "custom_id":
			c, err := validateCustomID(TemplateCustomIDPrefix+ToString(v), nil)
			if err != nil {
				return nil, err
			}
			convertedCheckbox[k] = c
		default:
			convertedCheckbox[k] = v
		}
	}

	c, err := CreateComponent(discordgo.CheckboxComponent, convertedCheckbox)
	if err == nil {
		checkbox = c.(discordgo.Checkbox)
	}

	return &checkbox, err
}

func listValues(value any) []any {
	val, _ := indirect(reflect.ValueOf(value))
	if val.Kind() != reflect.Slice {
		return []any{value}
	}
	values := make([]any, val.Len())
	for i := range values {
		values[i] = val.Index(i).Interface()
	}
	return values
}

func CreateOverflowMenu(values ...any) (*discordgo.OverflowMenu, error) {
	var messageSdict map[string]any
	switch t := values[0].(type) {
	case SDict:
		messageSdict = t
	case *SDict:
		messageSdict = *t
	case map[string]any:
		messageSdict = t
	case *discordgo.OverflowMenu:
		return t, nil
	case discordgo.OverflowMenu:
		return &t, nil
	default:
		dict, err := StringKeyDictionary(values...)
		if err != nil {
			return nil, err
		}
		messageSdict = dict
	}

	menu := &discordgo.OverflowMenu{}
	for k, v := range messageSdict {
		switch strings.ToLower(k) {
		case "groups":
			if len(menu.Groups) > 0 {
				return nil, errors.New("overflow menu takes either groups or items, not both")
			}
			for _, g := range listValues(v) {
				group, err := createOverflowMenuGroup(g)
				if err != nil {
					return nil, err
				}
				menu.Groups = append(menu.Groups, group)
			}
		case "items":
			if len(menu.Groups) > 0 {
				return nil, errors.New("overflow menu takes either groups or items, not both")
			}
			group, err := createOverflowMenuGroup(map[string]any{"items": v})
			if err != nil {
				return nil, err
			}
			menu.Groups = []discordgo.OverflowMenuGroup{group}
		default:
			return nil, errors.New(`invalid key "` + k + `" passed to overflow menu builder`)
		}
	}

	const maxItems = 8 // discord limitation
	if len(menu.Groups) < 1 || len(menu.Groups) > maxItems {
		return nil, errors.New("invalid number of groups in overflow menu, must have between 1 and 8")
	}
	total := 0
	for _, g := range menu.Groups {
		total += len(g.Components)
	}
	if total > maxItems {
		return nil, errors.New("too many items in overflow menu, max 8 across all groups")
	}

	return menu, nil
}

func createOverflowMenuGroup(value any) (group discordgo.OverflowMenuGroup, err error) {
	if g, ok := value.(discordgo.OverflowMenuGroup); ok {
		return g, nil
	}

	m, ok := asStringMap(value)
	if !ok {
		return group, errors.New("overflow menu group must be an sdict")
	}

	for k, v := range m {
		switch strings.ToLower(k) {
		case "label":
			group.Label = ToString(v)
			if len([]rune(group.Label)) > 80 {
				return group, errors.New("overflow menu group label too long, max 80 characters")
			}
		case "items":
			for _, i := range listValues(v) {
				item, err := createMenuActionItem(i)
				if err != nil {
					return group, err
				}
				group.Components = append(group.Components, item)
			}
		default:
			return group, errors.New(`invalid key "` + k + `" passed to overflow menu group`)
		}
	}

	if len(group.Components) < 1 {
		return group, errors.New("overflow menu group must have at least 1 item")
	}
	return group, nil
}

func createMenuActionItem(value any) (item discordgo.MenuActionItem, err error) {
	switch t := value.(type) {
	case discordgo.MenuActionItem:
		return t, nil
	case *discordgo.MenuActionItem:
		return *t, nil
	}

	m, ok := asStringMap(value)
	if !ok {
		return item, errors.New("overflow menu item must be an sdict")
	}

	converted := make(map[string]any)
	for k, v := range m {
		switch strings.ToLower(k) {
		case "style":
			style, err := parseMenuActionItemStyle(v)
			if err != nil {
				return item, err
			}
			converted["style"] = style
		case "link":
			converted["url"] = v
		default:
			converted[k] = v
		}
	}

	c, err := CreateComponent(discordgo.MenuActionItemComponent, converted)
	if err != nil {
		return item, err
	}
	item = c.(discordgo.MenuActionItem)

	if l := len([]rune(item.Label)); l < 1 || l > 80 {
		return item, errors.New("overflow menu item label must be between 1 and 80 characters")
	}
	if len([]rune(item.Description)) > 100 {
		return item, errors.New("overflow menu item description too long, max 100 characters")
	}
	if item.Style == discordgo.MenuActionItemStyleLink {
		if item.URL == "" {
			return item, errors.New("a url field is required for a link overflow menu item")
		}
		item.CustomID = ""
	} else if item.URL != "" {
		return item, errors.New("only link overflow menu items can have a url")
	}
	return item, nil
}

func parseMenuActionItemStyle(v any) (discordgo.MenuActionItemStyle, error) {
	switch strings.ToLower(ToString(v)) {
	case "default", "primary", "secondary", "1":
		return discordgo.MenuActionItemStyleDefault, nil
	case "danger", "destructive", "red", "2":
		return discordgo.MenuActionItemStyleDanger, nil
	case "link", "url", "3":
		return discordgo.MenuActionItemStyleLink, nil
	}
	return 0, errors.New("invalid overflow menu item style")
}

func CreateColorPicker(values ...any) (*discordgo.ColorPicker, error) {
	var messageSdict map[string]any
	switch t := values[0].(type) {
	case SDict:
		messageSdict = t
	case *SDict:
		messageSdict = *t
	case map[string]any:
		messageSdict = t
	case *discordgo.ColorPicker:
		return t, nil
	case discordgo.ColorPicker:
		return &t, nil
	default:
		dict, err := StringKeyDictionary(values...)
		if err != nil {
			return nil, err
		}
		messageSdict = dict
	}

	picker := &discordgo.ColorPicker{}
	for k, v := range messageSdict {
		switch strings.ToLower(k) {
		case "custom_id":
			id := ToString(v)
			if id == "" {
				return nil, errors.New("color picker requires a custom_id")
			}
			c, err := validateCustomID(TemplateCustomIDPrefix+id, nil)
			if err != nil {
				return nil, err
			}
			picker.CustomID = c
		case "required":
			required := v != nil && v != false
			picker.Required = &required
		case "default":
			color, err := parseColor(v)
			if err != nil {
				return nil, err
			}
			picker.Default = &color
		default:
			return nil, errors.New(`invalid key "` + k + `" passed to color picker builder`)
		}
	}

	if picker.CustomID == "" {
		return nil, errors.New("color picker requires a custom_id")
	}
	return picker, nil
}

// parseColor accepts an int or a hex string such as "#5865F2" or "0x5865F2".
func parseColor(v any) (int, error) {
	color := 0
	if str, ok := v.(string); ok {
		str = strings.TrimSpace(str)
		hex, isHex := strings.CutPrefix(str, "#")
		if !isHex {
			hex, isHex = strings.CutPrefix(strings.ToLower(str), "0x")
		}
		if isHex {
			parsed, err := strconv.ParseInt(hex, 16, 64)
			if err != nil {
				return 0, errors.New("invalid hex color")
			}
			color = int(parsed)
		} else {
			color = tmplToInt(str)
		}
	} else {
		color = tmplToInt(v)
	}

	if color < 0 || color > 0xFFFFFF {
		return 0, errors.New("invalid color, must be between 0 and 0xFFFFFF")
	}
	return color, nil
}

func CreateCollapsible(msgFiles *[]*discordgo.File, values ...any) (*discordgo.Collapsible, error) {
	var messageSdict map[string]any
	switch t := values[0].(type) {
	case SDict:
		messageSdict = t
	case *SDict:
		messageSdict = *t
	case map[string]any:
		messageSdict = t
	case *discordgo.Collapsible:
		return t, nil
	case discordgo.Collapsible:
		return &t, nil
	default:
		dict, err := StringKeyDictionary(values...)
		if err != nil {
			return nil, err
		}
		messageSdict = dict
	}

	collapsible := &discordgo.Collapsible{}
	for k, v := range messageSdict {
		switch strings.ToLower(k) {
		case "items":
			for _, i := range listValues(v) {
				item, err := createCollapsibleItem(msgFiles, i)
				if err != nil {
					return nil, err
				}
				collapsible.Items = append(collapsible.Items, item)
			}
		default:
			return nil, errors.New(`invalid key "` + k + `" passed to collapsible builder`)
		}
	}

	if len(collapsible.Items) < 1 || len(collapsible.Items) > 10 {
		return nil, errors.New("invalid number of collapsible items, must have between 1 and 10")
	}
	return collapsible, nil
}

func createCollapsibleItem(msgFiles *[]*discordgo.File, value any) (item discordgo.CollapsibleItem, err error) {
	if i, ok := value.(discordgo.CollapsibleItem); ok {
		return i, nil
	}

	m, ok := asStringMap(value)
	if !ok {
		return item, errors.New("collapsible item must be an sdict")
	}

	for k, v := range m {
		switch strings.ToLower(k) {
		case "label":
			item.Label = ToString(v)
		case "description":
			item.Description = ToString(v)
		case "expanded":
			item.Expanded = v != nil && v != false
		case "components":
			item.Components, err = CreateComponentArray(msgFiles, v)
			if err != nil {
				return item, err
			}
		default:
			return item, errors.New(`invalid key "` + k + `" passed to collapsible item`)
		}
	}

	if l := len([]rune(item.Label)); l < 1 || l > 100 {
		return item, errors.New("collapsible item label must be between 1 and 100 characters")
	}
	if len([]rune(item.Description)) > 100 {
		return item, errors.New("collapsible item description too long, max 100 characters")
	}
	if len(item.Components) < 1 {
		return item, errors.New("collapsible item must have at least 1 component")
	}
	for _, c := range item.Components {
		switch c.Type() {
		case discordgo.ActionsRowComponent, discordgo.SectionComponent, discordgo.TextDisplayComponent,
			discordgo.MediaGalleryComponent, discordgo.FileComponent, discordgo.SeparatorComponent:
		default:
			return item, errors.New("collapsible items can only hold action rows, sections, text, galleries, files and separators")
		}
	}
	return item, nil
}

func CreateComponentArray(msgFiles *[]*discordgo.File, values ...any) ([]discordgo.TopLevelComponent, error) {
	if len(values) < 1 {
		return nil, nil
	}

	if m, ok := values[0].([]discordgo.TopLevelComponent); len(values) == 1 && ok {
		return m, nil
	}

	compBuilder, err := CreateComponentBuilder(values...)
	if err != nil {
		return nil, err
	}

	components := []discordgo.TopLevelComponent{}

	for i, key := range compBuilder.Components {
		val := compBuilder.Values[i]

		switch strings.ToLower(key) {
		case "interactive_components":
			if val == nil {
				continue
			}
			v, _ := indirect(reflect.ValueOf(val))
			if v.Kind() == reflect.Slice {
				distributedComponents, err := distributeComponentsIntoActionsRows(v)
				if err != nil {
					return nil, err
				}
				components = append(components, distributedComponents...)
			} else if row, ok := val.(*discordgo.ActionsRow); ok {
				components = append(components, row)
			} else {
				var component discordgo.InteractiveComponent
				switch comp := val.(type) {
				case *discordgo.SelectMenu:
					component = comp
				case *discordgo.Button:
					component = comp
				case *discordgo.OverflowMenu:
					component = comp
				default:
					return nil, errors.New("invalid component passed to send message builder")
				}
				components = append(components, &discordgo.ActionsRow{Components: []discordgo.InteractiveComponent{component}})
			}
		case "buttons":
			if val == nil {
				continue
			}
			v, _ := indirect(reflect.ValueOf(val))
			if v.Kind() == reflect.Slice {
				buttons := []*discordgo.Button{}
				const maxButtons = 25 // Discord limitation
				for i := 0; i < v.Len() && i < maxButtons; i++ {
					button, err := CreateButton(v.Index(i).Interface())
					if err != nil {
						return nil, err
					}
					buttons = append(buttons, button)
				}
				comps, err := distributeComponentsIntoActionsRows(reflect.ValueOf(buttons))
				if err != nil {
					return nil, err
				}
				components = append(components, comps...)
			} else {
				button, err := CreateButton(val)
				if err != nil {
					return nil, err
				}
				if button.Style == discordgo.LinkButton {
					button.CustomID = ""
				}
				components = append(components, &discordgo.ActionsRow{Components: []discordgo.InteractiveComponent{button}})
			}
		case "menus":
			if val == nil {
				continue
			}
			v, _ := indirect(reflect.ValueOf(val))
			if v.Kind() == reflect.Slice {
				menus := []*discordgo.SelectMenu{}
				const maxMenus = 5 // Discord limitation
				for i := 0; i < v.Len() && i < maxMenus; i++ {
					menu, err := CreateSelectMenu(v.Index(i).Interface())
					if err != nil {
						return nil, err
					}
					menus = append(menus, menu)
				}
				comps, err := distributeComponentsIntoActionsRows(reflect.ValueOf(menus))
				if err != nil {
					return nil, err
				}
				components = append(components, comps...)
			} else {
				menu, err := CreateSelectMenu(val)
				if err != nil {
					return nil, err
				}
				components = append(components, &discordgo.ActionsRow{Components: []discordgo.InteractiveComponent{menu}})
			}
		case "section":
			if val == nil {
				continue
			}
			v, _ := indirect(reflect.ValueOf(val))
			if v.Kind() == reflect.Slice {
				sections := []discordgo.TopLevelComponent{}
				for i := 0; i < v.Len(); i++ {
					section, err := CreateSection(v.Index(i).Interface())
					if err != nil {
						return nil, err
					}
					sections = append(sections, section)
				}
				components = append(components, sections...)
			} else {
				section, err := CreateSection(val)
				if err != nil {
					return nil, err
				}
				components = append(components, section)
			}
		case "text":
			if val == nil {
				continue
			}
			v, _ := indirect(reflect.ValueOf(val))
			if v.Kind() == reflect.Slice {
				displays := []discordgo.TopLevelComponent{}
				for i := 0; i < v.Len(); i++ {
					display, err := CreateTextDisplay(v.Index(i).Interface())
					if err != nil {
						return nil, err
					}
					displays = append(displays, display)
				}
				components = append(components, displays...)
			} else {
				display, err := CreateTextDisplay(val)
				if err != nil {
					return nil, err
				}
				components = append(components, display)
			}
		case "gallery":
			if val == nil {
				continue
			}
			gallery, err := CreateGallery(val)
			if err != nil {
				return nil, err
			}
			components = append(components, gallery)
		case "file":
			if val == nil || msgFiles == nil {
				continue
			}
			v, _ := indirect(reflect.ValueOf(val))
			if v.Kind() == reflect.Slice {
				files := []discordgo.TopLevelComponent{}
				for i := 0; i < v.Len(); i++ {
					file, err := CreateFile(msgFiles, v.Index(i).Interface())
					if err != nil {
						return nil, err
					}
					files = append(files, file)
				}
				components = append(components, files...)
			} else {
				file, err := CreateFile(msgFiles, val)
				if err != nil {
					return nil, err
				}
				components = append(components, file)
			}
		case "separator":
			if val == nil {
				continue
			}
			v, _ := indirect(reflect.ValueOf(val))
			if v.Kind() == reflect.Slice {
				separators := []discordgo.TopLevelComponent{}
				for i := 0; i < v.Len(); i++ {
					separator := CreateSeparator(v.Index(i).Interface())
					separators = append(separators, separator)
				}
				components = append(components, separators...)
			} else {
				separator := CreateSeparator(val)
				components = append(components, separator)
			}
		case "container":
			if val == nil {
				continue
			}
			v, _ := indirect(reflect.ValueOf(val))
			if v.Kind() == reflect.Slice {
				containers := []discordgo.TopLevelComponent{}
				for i := 0; i < v.Len(); i++ {
					container, err := CreateContainer(msgFiles, v.Index(i).Interface())
					if err != nil {
						return nil, err
					}
					containers = append(containers, container)
				}
				components = append(components, containers...)
			} else {
				file, err := CreateContainer(msgFiles, val)
				if err != nil {
					return nil, err
				}
				components = append(components, file)
			}
		case "collapsible":
			if val == nil {
				continue
			}
			for _, v := range listValues(val) {
				collapsible, err := CreateCollapsible(msgFiles, v)
				if err != nil {
					return nil, err
				}
				components = append(components, collapsible)
			}
		default:
			return nil, errors.New(`invalid key "` + key + `" passed to component array builder.`)
		}

	}

	return components, nil
}

func CreateContainer(msgFiles *[]*discordgo.File, values ...any) (*discordgo.Container, error) {
	var messageSdict map[string]any
	switch t := values[0].(type) {
	case SDict:
		messageSdict = t
	case *SDict:
		messageSdict = *t
	case map[string]any:
		messageSdict = t
	case *discordgo.Container:
		return t, nil
	default:
		dict, err := StringKeyDictionary(values...)
		if err != nil {
			return nil, err
		}
		messageSdict = dict
	}

	convertedContainer := discordgo.Container{}
	for k, v := range messageSdict {
		switch strings.ToLower(k) {
		case "components":
			components, err := CreateComponentArray(msgFiles, v)
			if err != nil {
				return nil, err
			}
			convertedContainer.Components = append(convertedContainer.Components, components...)
		case "color":
			convertedContainer.AccentColor = tmplToInt(v)
		case "spoiler":
			if v == nil || v == false {
				continue
			}
			convertedContainer.Spoiler = true
		default:
			return nil, errors.New(`invalid key "` + k + `" passed to container builder.`)
		}
	}

	return &convertedContainer, nil
}

func distributeComponentsIntoActionsRows(components reflect.Value) (returnComponents []discordgo.TopLevelComponent, err error) {
	if components.Len() < 1 {
		return make([]discordgo.TopLevelComponent, 0), nil
	}

	const maxRows = 5       // Discord limitation
	const maxComponents = 5 // (per action row) Discord limitation
	v, _ := indirect(reflect.ValueOf(components.Index(0).Interface()))
	if v.Kind() == reflect.Slice {
		// slice within a slice. user is defining their own action row
		// layout; treat each slice as an action row
		for rowIdx := 0; rowIdx < components.Len() && rowIdx < maxRows; rowIdx++ {
			currentInputRow := reflect.ValueOf(components.Index(rowIdx).Interface())
			tempRow := discordgo.ActionsRow{}
			for compIdx := 0; compIdx < currentInputRow.Len() && compIdx < maxComponents; compIdx++ {
				var component discordgo.InteractiveComponent
				switch val := currentInputRow.Index(compIdx).Interface().(type) {
				case *discordgo.Button:
					component = val
				case *discordgo.SelectMenu:
					component = val
				case *discordgo.OverflowMenu:
					component = val
				default:
					return nil, errors.New("invalid component passed to send message builder")
				}
				if component.Type() == discordgo.SelectMenuComponent && len(tempRow.Components) > 0 {
					return nil, errors.New("a select menu cannot share an action row with other components")
				}
				tempRow.Components = append(tempRow.Components, component)
				if component.Type() == discordgo.SelectMenuComponent {
					break // move on to next row
				}
			}
			returnComponents = append(returnComponents, &tempRow)
		}
	} else {
		currentComponents := make([]discordgo.InteractiveComponent, 0)
		for i := 0; i < components.Len() && i < maxRows*maxComponents; i++ {
			var component discordgo.InteractiveComponent
			var isMenu bool

			switch val := components.Index(i).Interface().(type) {
			case *discordgo.Button:
				component = val
			case *discordgo.SelectMenu:
				isMenu = true
				component = val
			case *discordgo.OverflowMenu:
				component = val
			default:
				return nil, errors.New("invalid component passed to send message builder")
			}

			availableSpace := 5 - len(currentComponents)
			if !isMenu && availableSpace > 0 || isMenu && availableSpace == 5 {
				currentComponents = append(currentComponents, component)
			} else {
				returnComponents = append(returnComponents, &discordgo.ActionsRow{Components: slices.Clone(currentComponents)})
				currentComponents = []discordgo.InteractiveComponent{component}
			}

			// if it's a menu, the row is full now, append and start a new one
			if isMenu {
				returnComponents = append(returnComponents, &discordgo.ActionsRow{Components: []discordgo.InteractiveComponent{component}})
				currentComponents = []discordgo.InteractiveComponent{}
			}

			if i == components.Len()-1 && len(currentComponents) > 0 { // if we're at the end, append the last row
				returnComponents = append(returnComponents, &discordgo.ActionsRow{Components: slices.Clone(currentComponents)})
			}
		}
	}
	return
}

// validateCustomID sets a unique custom ID based on componentIndex if needed
// and returns an error if id is already in used
func validateCustomID(id string, used map[string]bool) (string, error) {
	if id == "" {
		id = fmt.Sprint(len(used))
	}

	if !strings.HasPrefix(id, TemplateCustomIDPrefix) {
		id = fmt.Sprint(TemplateCustomIDPrefix, id)
	}

	const maxCIDLength = 100 // discord limitation
	if len(id) > maxCIDLength {
		return "", fmt.Errorf("custom id too long (max %d chars)", maxCIDLength-len(TemplateCustomIDPrefix))
	}

	return id, nil
}

// validateCustomIDs sets unique custom IDs for any component in the action
// rows provided in the slice, sets any link buttons' ids to an empty string,
// and returns an error if duplicate custom ids are used.
func validateTopLevelComponentsCustomIDs(rows []discordgo.TopLevelComponent, used map[string]bool) error {
	if used == nil {
		used = make(map[string]bool)
	}
	for rowIdx := range rows {
		var rowComps []discordgo.InteractiveComponent
		switch r := rows[rowIdx].(type) {
		case *discordgo.ActionsRow:
			rowComps = r.Components
		case *discordgo.Section:
			if c, ok := r.Accessory.(discordgo.InteractiveComponent); ok {
				rowComps = []discordgo.InteractiveComponent{c}
			} else {
				continue
			}
		case *discordgo.Container:
			err := validateTopLevelComponentsCustomIDs(r.Components, used)
			if err != nil {
				return err
			}
			continue
		case *discordgo.Collapsible:
			for i := range r.Items {
				err := validateTopLevelComponentsCustomIDs(r.Items[i].Components, used)
				if err != nil {
					return err
				}
			}
			continue
		default:
			continue
		}
		for compIdx := 0; compIdx < len(rowComps); compIdx++ {
			var err error
			switch c := (rowComps)[compIdx].(type) {
			case *discordgo.Button:
				if c.Style == discordgo.LinkButton {
					c.CustomID = ""
					continue
				}
				c.CustomID, err = validateCustomID(c.CustomID, used)
				used[c.CustomID] = true
			case *discordgo.SelectMenu:
				c.CustomID, err = validateCustomID(c.CustomID, used)
				used[c.CustomID] = true
			case *discordgo.OverflowMenu:
				err = validateOverflowMenuCustomIDs(c, used)
			}
			if err != nil {
				return err
			}
		}
	}
	return nil
}

func validateOverflowMenuCustomIDs(menu *discordgo.OverflowMenu, used map[string]bool) error {
	for g := range menu.Groups {
		items := menu.Groups[g].Components
		for i := range items {
			if items[i].Style == discordgo.MenuActionItemStyleLink {
				items[i].CustomID = ""
				continue
			}
			var err error
			items[i].CustomID, err = validateCustomID(items[i].CustomID, used)
			if err != nil {
				return err
			}
			used[items[i].CustomID] = true
		}
	}
	return nil
}
