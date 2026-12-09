package web

// Form validation tools
// Pass it a struct and it will validate each field
// depending on struct tags
//
// struct: `valid:"traverse"`
//	  - Validates the struct or slice
// float/int: `valid:"{min],{max}"` or (for int64's) `valid:"role/channel,{allowEmpty}}"
//    - Makes sure the float/int is whitin min and max
// normal string: `valid:",{minLen},{maxLen},opts..."` or `valid:",{maxLen},opts..."`
//    - Makes sure the string is shorter than maxLen and bigger than minLen
// regex string: `valid:"regex,{maxLen}"`
//    - Makes sure the string is shorter than maxLen
//    - Makes sure the regex compiles without errors and isn't too complex
// template string: `valid:"tmpl,{maxLen}"`
//    - Makes sure the string is shorter than maxLen)
//    - Makes sure the templates parses without errors
// channel string:  `valid:"channel,{allowEmpty}"`
//    - Makes sure the channel is part of the guild
// role string:  `valid:"role,{allowEmpty}"`
//    - Makes sure the role is part of the guild
//
// []int64 and []string applies the validation tags on the individual elements
//
// if the struct also implements CustomValidator then that will also be ran
import (
	"context"
	"errors"
	"fmt"
	"github.com/botlabs-gg/yagpdb/v2/bot"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/botlabs-gg/yagpdb/v2/common"
	"github.com/botlabs-gg/yagpdb/v2/common/templates"
	"github.com/botlabs-gg/yagpdb/v2/lib/discordgo"
	"github.com/botlabs-gg/yagpdb/v2/lib/dstate"
	"github.com/lib/pq"
	"github.com/volatiletech/null/v8"
	"github.com/volatiletech/sqlboiler/v4/types"
)

type CustomValidator interface {
	Validate(tmplData TemplateData, guild int64) (ok bool)
}

type ValidationTag struct {
	values []string
}

func ParseValidationTag(tag string) *ValidationTag {
	fields := strings.Split(tag, ",")
	return &ValidationTag{
		values: fields,
	}
}

func (p *ValidationTag) Str(index int) (string, bool) {
	if len(p.values) <= index {
		return "", false
	}
	return p.values[index], true
}

func (p *ValidationTag) Float(index int) (float64, bool) {
	s, ok := p.Str(index)
	if !ok {
		return 0, false
	}

	f, err := strconv.ParseFloat(s, 64)
	return f, err == nil
}

func (p *ValidationTag) Int(index int) (int, bool) {
	f, ok := p.Float(index)
	return int(f), ok
}

func (p *ValidationTag) Len() int {
	return len(p.values)
}

var (
	ErrChannelNotFound = errors.New("channel not found")
	ErrRoleNotFound    = errors.New("role not found")
)

// Probably needs some cleaning up
func ValidateForm(guild *dstate.GuildSet, tmpl TemplateData, form any) bool {

	ok := true

	v := reflect.Indirect(reflect.ValueOf(form))
	t := v.Type()

	// Walk over each field and look for valid tag
	numFields := v.NumField()
	for i := range numFields {
		tField := t.Field(i)
		tag := tField.Tag
		validationStr := tag.Get("valid")
		if validationStr == "" {
			continue
		}

		validationTag := ParseValidationTag(validationStr)
		vField := v.Field(i)

		var err error

		// Perform validation based on value type
		switch cv := vField.Interface().(type) {
		case int:
			min, max, onlyMin := readMinMax(validationTag)
			err = ValidateIntMinMaxField(int64(cv), int64(min), int64(max), onlyMin)
		case int64:
			var keep bool
			keep, err = ValidateIntField(cv, validationTag, guild, false)
			if err == nil && !keep {
				vField.SetInt(0)
			}
		case null.Int64:
			var keep bool
			keep, err = ValidateIntField(cv.Int64, validationTag, guild, false)
			if err == nil && !keep {
				vField.Set(reflect.ValueOf(null.Int64{}))
			}
		case float64:
			min, max, onlyMin := readMinMax(validationTag)
			err = ValidateFloatField(cv, min, max, onlyMin)
		case float32:
			min, max, onlyMin := readMinMax(validationTag)
			err = ValidateFloatField(float64(cv), min, max, onlyMin)
		case string:
			var newS string
			newS, err = ValidateStringField(cv, validationTag, guild)
			if err == nil {
				vField.SetString(newS)
			}
		case []string:
			newSlice := make([]string, 0, len(cv))
			for _, s := range cv {
				newS, e := ValidateStringField(s, validationTag, guild)
				if e != nil {
					err = e
					break
				}

				if newS != "" && !slices.Contains(newSlice, newS) {
					newSlice = append(newSlice, newS)
				}
			}
			vField.Set(reflect.ValueOf(newSlice))
		case []int64:
			newSlice, e := ValidateIntSliceField(cv, validationTag, guild)
			if e != nil {
				err = e
				break
			}

			vField.Set(reflect.ValueOf(newSlice))
		case pq.Int64Array:
			newSlice, e := ValidateIntSliceField(cv, validationTag, guild)
			if e != nil {
				err = e
				break
			}

			vField.Set(reflect.ValueOf(pq.Int64Array(newSlice)))
		case types.Int64Array:
			newSlice, e := ValidateIntSliceField(cv, validationTag, guild)
			if e != nil {
				err = e
				break
			}

			vField.Set(reflect.ValueOf(types.Int64Array(newSlice)))
		default:
			// Recurse if it's another struct
			switch tField.Type.Kind() {
			case reflect.Struct, reflect.Pointer:
				addr := reflect.Indirect(vField).Addr()
				innerOk := ValidateForm(guild, tmpl, addr.Interface())
				if !innerOk {
					ok = false
				}
			case reflect.Slice:
				sl := reflect.Indirect(vField)
				for i := 0; i < sl.Len(); i++ {
					innerOk := ValidateForm(guild, tmpl, sl.Index(i).Addr().Interface())
					ok = ok && innerOk
				}
			}
		}

		if err != nil {
			tmpl.AddAlerts(ErrorAlert(tField.Name, ": ", err.Error()))
			ok = false
		}
	}

	if validator, okc := form.(CustomValidator); okc {
		ok2 := validator.Validate(tmpl, guild.ID)
		if !ok2 {
			ok = false
		}
	}

	return ok
}

func readMinMax(valid *ValidationTag) (float64, float64, bool) {

	min, _ := valid.Float(0)
	max, _ := valid.Float(1)

	return min, max, valid.values[1] == "" // Last value is a flag which represents that only min value is provided
}

func ValidateIntSliceField(is []int64, tags *ValidationTag, guild *dstate.GuildSet) (filtered []int64, err error) {
	filtered = make([]int64, 0, len(is))
	for _, integer := range is {
		keep, err := ValidateIntField(integer, tags, guild, true)
		if err != nil {
			return filtered, err
		}

		if keep && !slices.Contains(filtered, integer) {
			filtered = append(filtered, integer)
		}
	}

	return filtered, nil
}

func ValidateIntField(i int64, tags *ValidationTag, guild *dstate.GuildSet, forceAllowEmpty bool) (keep bool, err error) {
	kind, _ := tags.Str(0)

	if kind != "role" && kind != "channel" {
		// Treat as min max
		min, max, onlyMin := readMinMax(tags)
		return true, ValidateIntMinMaxField(i, int64(min), int64(max), onlyMin)
	}

	if kind == "" {
		return true, nil
	}

	// Treat any non empty and non-"false" true
	allowEmpty := forceAllowEmpty
	if !allowEmpty {
		if allow, ok := tags.Str(1); ok {
			if strings.ToLower(allow) != "false" && allow != "-" && allow != "" {
				allowEmpty = true
			}
		}
	}

	// Check what kind of string field it is, and perform the needed vliadation depending on type
	switch kind {
	case "role":
		err = ValidateRoleField(i, guild.Roles, allowEmpty)
	case "channel":
		err = ValidateChannelField(i, guild.Channels, allowEmpty)
	default:
		logger.WithField("kind", kind).Error("UNKNOWN INT TYPE IN VALIDATION! (typo maybe?)")
	}

	if (err != nil || i == 0) && allowEmpty {
		return false, nil
	}

	return true, err

}

func ValidateIntMinMaxField(i int64, min, max int64, onlyMin bool) error {

	if onlyMin {
		if i < min {
			return fmt.Errorf("should be at least %d", min)
		}
		return nil
	}

	if min != max && (i < min || i > max) {
		return fmt.Errorf("out of range (%d - %d)", min, max)
	}

	return nil
}

func ValidateFloatField(f float64, min, max float64, onlyMin bool) error {

	if onlyMin {
		if f < min {
			return fmt.Errorf("should be at least %f", min)
		}
		return nil
	}

	if min != max && (f < min || f > max) {
		return fmt.Errorf("out of range (%f - %f)", min, max)
	}

	return nil
}

func ValidateRegexField(s string, max int) error {
	if utf8.RuneCountInString(s) > max {
		return fmt.Errorf("too long (max %d)", max)
	}

	return common.CheckUserRegex(s, common.MaxTriggerRegexProgramSize)
}

func ValidateStringField(s string, tags *ValidationTag, guild *dstate.GuildSet) (str string, err error) {
	maxLen := 2000

	str = s

	kind, _ := tags.Str(0)

	// Retrieve max len from tag is needed
	if kind == "template" || kind == "regex" || kind == "" {

		m, ok := tags.Int(1)
		if ok {
			maxLen = m
		}
	}

	// Treat any non empty and non-"false" true
	allowEmpty := false
	if allow, ok := tags.Str(1); ok {
		if strings.ToLower(allow) != "false" && allow != "-" && allow != "" {
			allowEmpty = true
		}
	}

	// Check what kind of string field it is, and perform the needed vliadation depending on type
	switch kind {
	case "template":
		err = ValidateTemplateField(s, maxLen)
	case "regex":
		err = ValidateRegexField(s, maxLen)
	case "role":
		parsedID, _ := strconv.ParseInt(s, 10, 64)
		err = ValidateRoleField(parsedID, guild.Roles, allowEmpty)
		if err != nil && allowEmpty {
			str = ""
			err = nil
		}
	case "channel":
		parsedID, _ := strconv.ParseInt(s, 10, 64)
		err = ValidateChannelField(parsedID, guild.Channels, allowEmpty)
		if err != nil && allowEmpty {
			str = ""
			err = nil
		}
	case "":
		min := -1

		startIndex := 2
		// If only 1 argument provided, its max, if 2 then it's min,max
		if newMax, ok := tags.Int(2); ok {
			min = maxLen
			maxLen = newMax
			startIndex = 3
		}

		for i := startIndex; i < len(tags.values); i++ {
			t, ok := tags.Str(i)
			if !ok {
				return str, errors.New("Failed reading tag: " + str)
			}
			switch t {
			case "trimspace":
				str = strings.TrimSpace(str)
			}
		}

		err = ValidateNormalStringField(str, min, maxLen)
	default:
		logger.WithField("kind", kind).Error("UNKNOWN STRING TYPE IN VALIDATION! (typo maybe?)")
	}

	return str, err
}

func ValidateNormalStringField(s string, min, max int) error {
	rCount := utf8.RuneCountInString(s)
	if rCount > max {
		return fmt.Errorf("too long (max %d)", max)
	}

	if rCount < min {
		return fmt.Errorf("too short (min %d)", min)
	}

	return nil
}

func ValidateTemplateField(s string, max int) error {
	if utf8.RuneCountInString(s) > max {
		return fmt.Errorf("too long (max %d)", max)
	}

	_, err := templates.NewContext(nil, nil, nil).Parse(s)
	return err
}

func ValidateChannelField(s int64, channels []dstate.ChannelState, allowEmpty bool) error {
	if s == 0 {
		if allowEmpty {
			return nil
		} else {
			return errors.New("no channel specified")
		}
	}

	for _, v := range channels {
		if s == v.ID {
			return nil
		}
	}

	return ErrChannelNotFound
}

func ValidateRoleField(s int64, roles []discordgo.Role, allowEmpty bool) error {
	if s == 0 {
		if allowEmpty {
			return nil
		} else {
			return errors.New("no role specified (or role is above bot)")
		}
	}

	for _, v := range roles {
		if s == v.ID {
			return nil
		}
	}

	return ErrRoleNotFound
}

// EditorIsAboveRole follows Discord's rule that you can only hand out roles below your own, so a
// control panel editor can't make the bot give out a role ranked above themselves.
func EditorIsAboveRole(ctx context.Context, g *dstate.GuildSet, roleID int64) bool {
	member := ContextMember(ctx)
	role := g.GetRole(roleID)
	if member == nil || member.User == nil || role == nil {
		return false
	}
	return bot.IsMemberAboveRole(g, dstate.MemberStateFromMember(member), role)
}

// SavedRolesForm is implemented by forms with grantable roles that may already be saved, so editors
// below a role someone else configured can still re-save the rest of the form.
type SavedRolesForm interface {
	SavedRoles(ctx context.Context, guildID int64) ([]int64, error)
}

// validateGrantableRoles checks every role field tagged grantable:"true", which the bot assigns to
// members, against the editor's own highest role. Roles already saved are left alone.
func validateGrantableRoles(ctx context.Context, g *dstate.GuildSet, tmpl TemplateData, form any) bool {
	var saved []int64
	if withSaved, ok := form.(SavedRolesForm); ok {
		var err error
		saved, err = withSaved.SavedRoles(ctx, g.ID)
		if err != nil {
			CtxLogger(ctx).WithError(err).Error("failed retrieving saved roles")
			tmpl.AddAlerts(ErrorAlert("Failed checking the roles already saved, please try again"))
			return false
		}
	}

	if !grantableRolesBelowEditor(ctx, g, saved, reflect.ValueOf(form)) {
		tmpl.AddAlerts(ErrorAlert("You can only pick roles below your own highest role"))
		return false
	}
	return true
}

func grantableRolesBelowEditor(ctx context.Context, g *dstate.GuildSet, saved []int64, v reflect.Value) bool {
	v = reflect.Indirect(v)
	if v.Kind() != reflect.Struct {
		return true
	}

	for i := 0; i < v.NumField(); i++ {
		field := v.Type().Field(i)
		value := v.Field(i)
		if value.Kind() == reflect.Struct && (field.IsExported() || field.Anonymous) {
			if !grantableRolesBelowEditor(ctx, g, saved, value) {
				return false
			}
			continue
		}

		if !field.IsExported() || field.Tag.Get("grantable") != "true" {
			continue
		}

		var roles []int64
		switch {
		case value.Kind() == reflect.Int64:
			roles = []int64{value.Int()}
		case value.Kind() == reflect.Slice && value.Type().Elem().Kind() == reflect.Int64:
			for j := 0; j < value.Len(); j++ {
				roles = append(roles, value.Index(j).Int())
			}
		}

		for _, roleID := range roles {
			if roleID != 0 && !slices.Contains(saved, roleID) && !EditorIsAboveRole(ctx, g, roleID) {
				return false
			}
		}
	}
	return true
}
