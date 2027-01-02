package world

import (
	"math"
	"slices"
	"strconv"
)

// valueForSchema converts representable values to the native property type.
// Numeric schemas must read bytes as integers before trying the permissive
// boolean decoder. Leave out-of-range values unchanged instead of narrowing.
func valueForSchema(value, schemaValue any) any {
	switch schemaValue.(type) {
	case bool:
		if b, ok := boolProperty(value); ok {
			return b
		}
	case uint8:
		if n, ok := intProperty(value); ok {
			if n < 0 || n > math.MaxUint8 {
				return value
			}
			return uint8(n)
		}
		if b, ok := boolProperty(value); ok {
			return uint8(canonicalStateBoolInt(b))
		}
	case int32:
		if n, ok := intProperty(value); ok {
			if n < math.MinInt32 || n > math.MaxInt32 {
				return value
			}
			return int32(n)
		}
		if b, ok := boolProperty(value); ok {
			return int32(canonicalStateBoolInt(b))
		}
	case int:
		if n, ok := intProperty(value); ok {
			return int(n)
		}
	}
	return value
}

func nativeBool(b bool, schema any) any {
	if _, ok := schema.(uint8); ok {
		if b {
			return uint8(1)
		}
		return uint8(0)
	}
	return b
}

func boolProperty(value any) (bool, bool) {
	switch value := value.(type) {
	case bool:
		return value, true
	case uint8:
		return value != 0, true
	case int8:
		return value != 0, true
	case int32:
		if value == 0 || value == 1 {
			return value == 1, true
		}
	case int:
		if value == 0 || value == 1 {
			return value == 1, true
		}
	case string:
		if value == "true" {
			return true, true
		}
		if value == "false" {
			return false, true
		}
	}
	return false, false
}

func stringProperty(value any) (string, bool) {
	text, ok := value.(string)
	if ok {
		return text, true
	}
	return "", false
}

func intProperty(value any) (int, bool) {
	switch value := value.(type) {
	case int:
		return value, true
	case int8:
		return int(value), true
	case int16:
		return int(value), true
	case int32:
		return int(value), true
	case int64:
		if value < math.MinInt || value > math.MaxInt {
			return 0, false
		}
		return int(value), true
	case uint8:
		return int(value), true
	case uint16:
		return int(value), true
	case uint32:
		if uint64(value) > math.MaxInt {
			return 0, false
		}
		return int(value), true
	case string:
		n, err := strconv.Atoi(value)
		return n, err == nil
	}
	return 0, false
}

func canonicalStateBoolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func intPropertyValue(value any) int32 {
	n, _ := intProperty(value)
	return int32(n)
}

func nativeBoolValue(value any) bool {
	b, _ := boolProperty(value)
	return b
}

func nativePropertyText(props map[string]any, keys ...string) string {
	for _, key := range keys {
		if text, ok := stringProperty(props[key]); ok {
			return text
		}
	}
	return ""
}

// Forward transforms.

// schemaValue passes the value through as the native schema types it.
func schemaValue(c ruleCtx, value any) (string, any, error) {
	return "", valueForSchema(value, c.nativeProps[c.target]), nil
}

// consume drops the property.
func consume(ruleCtx, any) (string, any, error) { return "", consumed, nil }

// offset checks that the value is an integer from lo to hi and adds delta.
func offset(delta, lo, hi int, msg string) func(ruleCtx, any) (string, any, error) {
	return func(c ruleCtx, value any) (string, any, error) {
		n, ok := intProperty(value)
		if !ok || n < lo || n > hi {
			return "", nil, c.fail(msg, value)
		}
		return "", int32(n + delta), nil
	}
}

// checkInt checks that the value is an integer from lo to hi and drops it.
func checkInt(lo, hi int, msg string) func(ruleCtx, any) (string, any, error) {
	check := offset(0, lo, hi, msg)
	return func(c ruleCtx, value any) (string, any, error) {
		if _, _, err := check(c, value); err != nil {
			return "", nil, err
		}
		return "", consumed, nil
	}
}

// boolTo maps a boolean, negated if invert, to the native boolean type.
func boolTo(invert bool, msg string) func(ruleCtx, any) (string, any, error) {
	return func(c ruleCtx, value any) (string, any, error) {
		b, ok := boolProperty(value)
		if !ok {
			return "", nil, c.fail(msg, value)
		}
		return "", nativeBool(b != invert, c.nativeProps[c.target]), nil
	}
}

// checkBool checks that the value is a boolean and drops it.
func checkBool(msg string) func(ruleCtx, any) (string, any, error) {
	return func(c ruleCtx, value any) (string, any, error) {
		if _, ok := boolProperty(value); !ok {
			return "", nil, c.fail(msg, value)
		}
		return "", consumed, nil
	}
}

// flagOf maps one of values to the native boolean type, true for yes.
func flagOf(msg string, values []string, yes ...string) func(ruleCtx, any) (string, any, error) {
	return func(c ruleCtx, value any) (string, any, error) {
		text, ok := stringProperty(value)
		if !ok || !slices.Contains(values, text) {
			return "", nil, c.fail(msg, value)
		}
		return "", nativeBool(slices.Contains(yes, text), c.nativeProps[c.target]), nil
	}
}

// checkOneOf checks that the value is one of values and drops it.
func checkOneOf(msg string, values ...string) func(ruleCtx, any) (string, any, error) {
	return func(c ruleCtx, value any) (string, any, error) {
		text, ok := stringProperty(value)
		if !ok || !slices.Contains(values, text) {
			return "", nil, c.fail(msg, value)
		}
		return "", consumed, nil
	}
}

// stateEnum pairs Java values with native ones. A Java value may appear more
// than once, its first pair mapping it forward.
type stateEnum []struct{ canonical, native any }

// toEnum maps a Java string by the enum: invalid is the message for a value
// that is no string, unsupported for one the enum lacks.
func toEnum(e stateEnum, invalid, unsupported string) func(ruleCtx, any) (string, any, error) {
	return func(c ruleCtx, value any) (string, any, error) {
		text, ok := stringProperty(value)
		if !ok {
			return "", nil, c.fail(invalid, value)
		}
		for _, pair := range e {
			if pair.canonical == text {
				return "", pair.native, nil
			}
		}
		return "", nil, c.fail(unsupported, value)
	}
}

// Reverse transforms.

// drop discards the native property.
func drop(ruleCtx, any) error { return nil }

// toBool writes the native value as a boolean.
func toBool(c ruleCtx, value any) error {
	c.out[c.prop] = nativeBoolValue(value)
	return nil
}

// toBoolIf writes the native value as a boolean if it is one.
func toBoolIf(c ruleCtx, value any) error {
	if b, ok := boolProperty(value); ok {
		c.out[c.prop] = b
	}
	return nil
}

// notBool writes the negated native value as a boolean.
func notBool(c ruleCtx, value any) error {
	c.out[c.prop] = !nativeBoolValue(value)
	return nil
}

// toSame writes the native value as it is.
func toSame(c ruleCtx, value any) error {
	c.out[c.prop] = value
	return nil
}

// plus writes the native integer plus n.
func plus(n int32) func(ruleCtx, any) error {
	return func(c ruleCtx, value any) error {
		c.out[c.prop] = intPropertyValue(value) + n
		return nil
	}
}

// toInt writes the native integer.
var toInt = plus(0)

// flagTo writes yes for a true native boolean and no otherwise.
func flagTo(yes, no any) func(ruleCtx, any) error {
	return func(c ruleCtx, value any) error {
		if nativeBoolValue(value) {
			c.out[c.prop] = yes
		} else {
			c.out[c.prop] = no
		}
		return nil
	}
}

// flagToIf writes yes or no for a native boolean, if it is one.
func flagToIf(yes, no any) func(ruleCtx, any) error {
	return func(c ruleCtx, value any) error {
		if b, ok := boolProperty(value); ok {
			if b {
				c.out[c.prop] = yes
			} else {
				c.out[c.prop] = no
			}
		}
		return nil
	}
}

// fromInts maps a native integer back by the enum, failing with msg for one
// it lacks; with msg empty, such a value maps to nothing.
func fromInts(e stateEnum, msg string) func(ruleCtx, any) error {
	return func(c ruleCtx, value any) error {
		n := intPropertyValue(value)
		for _, pair := range e {
			if pair.native == n {
				c.out[c.prop] = pair.canonical
				return nil
			}
		}
		if msg == "" {
			return nil
		}
		return c.fail(msg, value)
	}
}

// fromStrings maps a native string back by the enum. invalid is the message
// for a value that is no string, unsupported for one the enum lacks; with
// unsupported empty, such a value stays as it is.
func fromStrings(e stateEnum, invalid, unsupported string) func(ruleCtx, any) error {
	return func(c ruleCtx, value any) error {
		text, ok := stringProperty(value)
		if !ok {
			return c.fail(invalid, value)
		}
		for _, pair := range e {
			if pair.native == text {
				c.out[c.prop] = pair.canonical
				return nil
			}
		}
		if unsupported != "" {
			return c.fail(unsupported, value)
		}
		c.out[c.prop] = text
		return nil
	}
}

// fixed restores the row's Java properties to v.
func fixed(v any) func(ruleCtx) error {
	return func(c ruleCtx) error {
		c.out[c.prop] = v
		return nil
	}
}

// unlessSet restores the row's Java property to v if no row wrote it.
func unlessSet(v any) func(ruleCtx) error {
	return func(c ruleCtx) error {
		if _, exists := c.out[c.prop]; !exists {
			c.out[c.prop] = v
		}
		return nil
	}
}

// setNative sets the row's native property to v.
func setNative(v any) func(ruleCtx) error {
	return func(c ruleCtx) error {
		c.out[c.target] = v
		return nil
	}
}

// flagOfInt maps a 0 or 1 to the native boolean type.
func flagOfInt(msg string) func(ruleCtx, any) (string, any, error) {
	return func(c ruleCtx, value any) (string, any, error) {
		n, ok := intProperty(value)
		if !ok || (n != 0 && n != 1) {
			return "", nil, c.fail(msg, value)
		}
		return "", nativeBool(n == 1, c.nativeProps[c.target]), nil
	}
}

// boolIntIf writes a native boolean as 0 or 1, if it is one.
func boolIntIf(c ruleCtx, value any) error {
	if b, ok := boolProperty(value); ok {
		c.out[c.prop] = int32(canonicalStateBoolInt(b))
	}
	return nil
}
