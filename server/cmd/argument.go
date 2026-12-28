package cmd

import (
	"fmt"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

// Line represents a command line holding command arguments that were passed upon the execution of the
// command. It is a convenience wrapper around a string slice.
type Line struct {
	args []string
	seen []string
	src  Source
	cmd  Command
}

// SyntaxError returns a translated syntax error.
func (line *Line) SyntaxError() error {
	if len(line.args) == 0 {
		return MessageSyntax.F(strings.Join(line.seen, " "), "", "")
	}
	next := strings.Join(line.args[1:], " ")
	if next != "" {
		next = " " + next
	}
	return MessageSyntax.F(strings.Join(line.seen, " ")+" ", line.args[0], next)
}

// UsageError returns a translated usage error.
func (line *Line) UsageError() error {
	return MessageUsage.F(line.cmd.Usage())
}

// Next reads the next argument from the command line and returns it. If there were no more arguments to
// consume, false is returned.
func (line *Line) Next() (string, bool) {
	v, ok := line.NextN(1)
	if !ok {
		return "", false
	}
	return v[0], true
}

// NextN reads the next N arguments from the command line and returns them. If there were not enough arguments
// (n arguments), false is returned.
func (line *Line) NextN(n int) ([]string, bool) {
	if len(line.args) < n {
		return nil, false
	}
	v := line.args[:n]
	return v, true
}

// RemoveNext consumes the next argument from the command line.
func (line *Line) RemoveNext() {
	line.RemoveN(1)
}

// RemoveN consumes the next N arguments from the command line.
func (line *Line) RemoveN(n int) {
	if len(line.args) < n {
		line.args = nil
		return
	}
	line.seen = append(line.seen, line.args[:n]...)
	line.args = line.args[n:]
}

// Leftover takes the leftover arguments from the command line.
func (line *Line) Leftover() []string {
	v := line.args
	line.args = nil
	return v
}

// Len returns the leftover length of the arguments in the command line.
func (line *Line) Len() int {
	return len(line.args)
}

// parser manages the parsing of a Line, turning the raw arguments into values which are then stored in the
// struct fields.
type parser struct {
	currentField string
}

// parseArgument parses the next argument from the command line passed and sets it to value v passed. If
// parsing was not successful, an error is returned.
func (p parser) parseArgument(line *Line, v reflect.Value, optional bool, name string, source Source, tx *world.Tx) (error, bool) {
	var err error
	i := v.Interface()
	if line.Len() == 0 && optional {
		// The command run didn't have enough arguments for this parameter, but
		// it was optional, so it does not matter. Make sure to clear the value
		// though.
		v.Set(reflect.Zero(v.Type()))
		return nil, false
	}
	switch i.(type) {
	case int, int8, int16, int32, int64:
		err = p.int(line, v)
	case uint, uint8, uint16, uint32, uint64:
		err = p.uint(line, v)
	case float32, float64:
		err = p.float(line, v)
	case string:
		err = p.string(line, v)
	case bool:
		err = p.bool(line, v)
	case mgl64.Vec3:
		err = p.vec3(line, v)
	case Varargs:
		err = p.varargs(line, v)
	case []Target:
		err = p.targets(line, v, tx)
	case Entities:
		err = p.selector(line, v, false, false)
	case OneEntity:
		err = p.selector(line, v, false, true)
	case Players:
		err = p.selector(line, v, true, false)
	case OnePlayer:
		err = p.selector(line, v, true, true)
	case SubCommand:
		err = p.sub(line, name)
	default:
		if param, ok := i.(Parameter); ok {
			err = param.Parse(line, v)
			break
		}
		if enum, ok := i.(Enum); ok {
			err = p.enum(line, v, enum, source)
			break
		}
		panic(fmt.Sprintf("non-command parameter type %T in command structure", i))
	}
	if err == nil {
		// The argument was parsed successfully, so it needs to be removed from the command line.
		line.RemoveNext()
	}
	return err, err == nil
}

// int ...
func (p parser) int(line *Line, v reflect.Value) error {
	arg, ok := line.Next()
	if !ok {
		return line.UsageError()
	}
	value, err := strconv.ParseInt(arg, 10, v.Type().Bits())
	if err != nil || !commandNumber(arg) {
		return MessageNumberInvalid.F(arg)
	}
	v.SetInt(value)
	return nil
}

// uint ...
func (p parser) uint(line *Line, v reflect.Value) error {
	arg, ok := line.Next()
	if !ok {
		return line.UsageError()
	}
	value, err := strconv.ParseUint(arg, 10, v.Type().Bits())
	if err != nil || !commandNumber(arg) {
		return MessageNumberInvalid.F(arg)
	}
	v.SetUint(value)
	return nil
}

// float ...
func (p parser) float(line *Line, v reflect.Value) error {
	arg, ok := line.Next()
	if !ok {
		return line.UsageError()
	}
	value, err := ParseNumber(arg, v.Type().Bits())
	if err != nil {
		return MessageNumberInvalid.F(arg)
	}
	v.SetFloat(value)
	return nil
}

// string ...
func (p parser) string(line *Line, v reflect.Value) error {
	arg, ok := line.Next()
	if !ok {
		return line.UsageError()
	}
	v.SetString(arg)
	return nil
}

// bool ...
func (p parser) bool(line *Line, v reflect.Value) error {
	arg, ok := line.Next()
	if !ok {
		return line.UsageError()
	}
	// StringReader.readBoolean accepts exactly "true" and "false".
	if arg != "true" && arg != "false" {
		return MessageBooleanInvalid.F(arg)
	}
	v.SetBool(arg == "true")
	return nil
}

const (
	maxCommandNumber     = 1e15
	maxCommandCoordinate = 30_000_000.0
)

// ParseNumber parses a decimal number as Brigadier's StringReader.readDouble
// does: only the characters 0-9, '.' and '-' (StringReader.isAllowedNumber)
// make up the number, so signs, exponents, hex, NaN and infinities are
// rejected. bitSize is 32 or 64, as for strconv.ParseFloat.
func ParseNumber(s string, bitSize int) (float64, error) {
	if !commandNumber(s) {
		return 0, fmt.Errorf("invalid number %q", s)
	}
	v, err := strconv.ParseFloat(s, bitSize)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) || math.Abs(v) > maxCommandNumber {
		return 0, fmt.Errorf("invalid number %q", s)
	}
	return v, nil
}

// javaNumber reports whether s is non-empty and consists only of the
// characters of StringReader.isAllowedNumber.
func commandNumber(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if (r < '0' || r > '9') && r != '.' && r != '-' {
			return false
		}
	}
	return true
}

// enum ...
func (p parser) enum(line *Line, val reflect.Value, v Enum, source Source) error {
	arg, ok := line.Next()
	if !ok {
		return line.UsageError()
	}
	opts := v.Options(source)
	ind := slices.IndexFunc(opts, func(s string) bool {
		return strings.EqualFold(s, arg)
	})
	if ind < 0 {
		return MessageParameterInvalid.F(arg)
	}
	val.SetString(opts[ind])
	return nil
}

// sub reads verifies a SubCommand against the next argument.
func (p parser) sub(line *Line, name string) error {
	arg, ok := line.Next()
	if !ok {
		return line.UsageError()
	}
	if strings.EqualFold(name, arg) {
		return nil
	}
	return MessageParameterInvalid.F(arg)
}

// vec3 parses three coordinates. Like Java WorldCoordinates, `~` is relative
// to the execution position per axis; `^` (LocalCoordinates) is relative to
// the execution rotation and must be used for all three axes.
func (p parser) vec3(line *Line, v reflect.Value) error {
	args, ok := line.NextN(3)
	if !ok {
		return line.UsageError()
	}
	pos, err := ResolveCoordinates(args, line.src)
	if err != nil {
		return err
	}
	v.Set(reflect.ValueOf(pos))
	// parseArgument consumes the final coordinate.
	line.RemoveN(2)
	return nil
}

// ResolveCoordinates resolves Java world (~) or local (^) coordinates relative
// to src, including execute contexts.
func ResolveCoordinates(args []string, src Source) (mgl64.Vec3, error) {
	local := 0
	for _, arg := range args {
		if strings.HasPrefix(arg, "^") {
			local++
		}
	}
	if local != 0 && local != 3 {
		return mgl64.Vec3{}, MessageParameterInvalid.F(strings.Join(args, " "))
	}
	var offsets mgl64.Vec3
	for i, arg := range args {
		value := strings.TrimLeft(arg, "~^")
		if len(arg)-len(value) > 1 {
			return mgl64.Vec3{}, MessageNumberInvalid.F(arg)
		}
		if value != "" {
			f, err := ParseNumber(value, 64)
			if err != nil {
				return mgl64.Vec3{}, MessageNumberInvalid.F(arg)
			}
			offsets[i] = f
		}
	}
	var pos mgl64.Vec3
	if local == 3 {
		pos = localCoordinates(anchorPosition(src), sourceRotation(src), offsets)
	} else {
		// WorldCoordinates.getPosition reads CommandSourceStack.getPosition: the
		// anchor applies to local coordinates only.
		var origin mgl64.Vec3
		if src != nil {
			origin = src.Position()
		}
		for i, arg := range args {
			pos[i] = offsets[i]
			if strings.HasPrefix(arg, "~") {
				pos[i] += origin[i]
			}
		}
	}
	for i := range 3 {
		if math.IsNaN(pos[i]) || math.IsInf(pos[i], 0) || math.Abs(pos[i]) > maxCommandCoordinate {
			return mgl64.Vec3{}, MessageParameterInvalid.F(strings.Join(args, " "))
		}
	}
	return pos, nil
}

// localCoordinates ports LocalCoordinates.getPosition: offsets are left, up
// and forwards relative to the execution rotation.
func localCoordinates(origin mgl64.Vec3, rotation cube.Rotation, offsets mgl64.Vec3) mgl64.Vec3 {
	const rad = math.Pi / 180
	yaw, pitch := rotation.Yaw(), rotation.Pitch()
	yCos, ySin := math.Cos((yaw+90)*rad), math.Sin((yaw+90)*rad)
	xCos, xSin := math.Cos(-pitch*rad), math.Sin(-pitch*rad)
	xCosUp, xSinUp := math.Cos((-pitch+90)*rad), math.Sin((-pitch+90)*rad)
	forwards := mgl64.Vec3{yCos * xCos, xSin, ySin * xCos}
	up := mgl64.Vec3{yCos * xCosUp, xSinUp, ySin * xCosUp}
	left := forwards.Cross(up).Mul(-1)
	return origin.Add(left.Mul(offsets[0])).Add(up.Mul(offsets[1])).Add(forwards.Mul(offsets[2]))
}

// anchorPosition ports EntityAnchorArgument.Anchor.apply: the execution
// position, raised to the executor's eyes when execute is anchored there.
func anchorPosition(src Source) mgl64.Vec3 {
	if src == nil {
		return mgl64.Vec3{}
	}
	pos := src.Position()
	if context, ok := ExecutionContextOf(src); ok && context.Anchor == Eyes {
		if eyed, ok := context.Executor.(interface{ EyeHeight() float64 }); ok {
			pos[1] += eyed.EyeHeight()
		}
	}
	return pos
}

func sourceRotation(src Source) cube.Rotation {
	if context, ok := ExecutionContextOf(src); ok {
		return context.Rotation
	}
	if rotated, ok := src.(interface{ Rotation() cube.Rotation }); ok {
		return rotated.Rotation()
	}
	return cube.Rotation{}
}

// varargs ...
func (p parser) varargs(line *Line, v reflect.Value) error {
	v.SetString(strings.Join(line.Leftover(), " "))
	return nil
}

// targets ...
func (p parser) targets(line *Line, v reflect.Value, tx *world.Tx) error {
	targets, err := p.parseTargets(line, tx)
	if err != nil {
		return err
	}
	if len(targets) == 0 {
		return MessageNoTargets.F()
	}
	v.Set(reflect.ValueOf(targets))
	return nil
}

// parseTargets parses one or more Targets from the Line passed.
func (p parser) parseTargets(line *Line, tx *world.Tx) ([]Target, error) {
	entities, players := targets(tx)
	first, ok := line.Next()
	if !ok {
		return nil, line.UsageError()
	}
	if strings.HasPrefix(first, "@") {
		if tx == nil {
			return nil, MessageNoTargets.F()
		}
		selector, err := parseSelector(first, line.src)
		if err != nil {
			return nil, err
		}
		return selector.selectTargets(line.src, tx, entities, players), nil
	}
	target, err := p.parsePlayer(first, players)
	if err != nil {
		return nil, err
	}
	return []Target{target}, nil
}

// parsePlayer attempts to find a target whose name matches the name passed.
func (p parser) parsePlayer(name string, players []NamedTarget) (Target, error) {
	if ind := slices.IndexFunc(players, func(target NamedTarget) bool {
		return strings.EqualFold(target.Name(), name)
	}); ind != -1 {
		return players[ind], nil
	}
	return nil, MessagePlayerNotFound.F()
}

// selector parses a target selector, entity UUID or player name without a
// transaction and stores it in v as one of Entities, OneEntity, Players or
// OnePlayer.
func (p parser) selector(line *Line, v reflect.Value, playersOnly, single bool) error {
	first, ok := line.Next()
	if !ok {
		return line.UsageError()
	}
	sel, err := parseSelectorInput(first, line.src, playersOnly, single)
	if err != nil {
		return err
	}
	switch v.Interface().(type) {
	case Entities:
		v.Set(reflect.ValueOf(Entities{sel: sel}))
	case OneEntity:
		v.Set(reflect.ValueOf(OneEntity{sel: sel}))
	case Players:
		v.Set(reflect.ValueOf(Players{sel: sel}))
	case OnePlayer:
		v.Set(reflect.ValueOf(OnePlayer{sel: sel}))
	}
	return nil
}
