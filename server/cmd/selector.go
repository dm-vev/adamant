package cmd

import (
	"cmp"
	"fmt"
	"math"
	"math/rand/v2"
	"reflect"
	"slices"
	"strings"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/scoreboard"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
	"github.com/google/uuid"
)

// ResolveTargets resolves a Java selector or player name relative to src, as
// a command argument would. Execute uses it for nested selector arguments.
func ResolveTargets(selector string, src Source, tx *world.Tx) ([]Target, error) {
	line := &Line{args: []string{selector}, src: src}
	return parser{}.parseTargets(line, tx)
}

// ScoreHolderName is Entity.getScoreboardName: players hold scores and join
// teams by their name, other entities by their UUID.
func ScoreHolderName(t Target) string {
	e, ok := t.(world.Entity)
	if !ok {
		return ""
	}
	if named, ok := t.(NamedTarget); ok && e.H().Type().EncodeEntity() == "minecraft:player" {
		return named.Name()
	}
	return e.H().UUID().String()
}

// executor returns the entity @s refers to: execute's executor when set,
// otherwise the source itself.
func executor(src Source) (Target, bool) {
	if context, ok := ExecutionContextOf(src); ok {
		if context.Executor == nil {
			return nil, false
		}
		return context.Executor, true
	}
	return src, src != nil
}

type selectorRange struct {
	min, max float64
	set      bool
}

func (r selectorRange) contains(v float64) bool {
	return !r.set || v >= r.min && v <= r.max
}

// negative reports a range with a set, negative end, which distance and
// level reject.
func (r selectorRange) negative() bool {
	return !math.IsInf(r.min, -1) && r.min < 0 || !math.IsInf(r.max, 1) && r.max < 0
}

// swapped reports a range whose minimum exceeds its maximum, which Java's
// integer and decimal bounds reject.
func (r selectorRange) swapped() bool {
	return r.min > r.max
}

// parseSelectorRange ports MinMaxBounds.Bounds.fromReader: one value or an
// inclusive range with at most one open end.
func parseSelectorRange(value string) (selectorRange, error) {
	r := selectorRange{min: math.Inf(-1), max: math.Inf(1), set: true}
	lo, hi, isRange := strings.Cut(value, "..")
	if !isRange {
		v, err := ParseNumber(value, 64)
		if err != nil {
			return r, err
		}
		r.min, r.max = v, v
		return r, nil
	}
	if lo == "" && hi == "" {
		return r, fmt.Errorf("empty range")
	}
	var err error
	if lo != "" {
		if r.min, err = ParseNumber(lo, 64); err != nil {
			return r, err
		}
	}
	if hi != "" {
		if r.max, err = ParseNumber(hi, 64); err != nil {
			return r, err
		}
	}
	return r, nil
}

// parseIntRange ports MinMaxBounds.Ints.fromReader: integer ends that are not
// swapped.
func parseIntRange(value string) (selectorRange, error) {
	r, err := parseSelectorRange(value)
	if err != nil {
		return r, err
	}
	for _, end := range []float64{r.min, r.max} {
		if !math.IsInf(end, 0) && end != math.Trunc(end) {
			return r, fmt.Errorf("range ends must be integers")
		}
	}
	if r.swapped() {
		return r, fmt.Errorf("swapped range")
	}
	return r, nil
}

// wrapDegrees ports Mth.wrapDegrees to [-180, 180).
func wrapDegrees(angle float64) float64 {
	angle = math.Mod(angle, 360)
	if angle >= 180 {
		angle -= 360
	}
	if angle < -180 {
		angle += 360
	}
	return angle
}

// rotationFilter ports EntitySelectorParser.createRotationPredicate: open
// ends default to 0 and 359 degrees, and a range whose wrapped minimum
// exceeds its maximum matches across the wrap.
func rotationFilter(r selectorRange, pitch bool) func(*world.Tx, Target) bool {
	lo, hi := 0.0, 359.0
	if !math.IsInf(r.min, -1) {
		lo = r.min
	}
	if !math.IsInf(r.max, 1) {
		hi = r.max
	}
	lo, hi = wrapDegrees(lo), wrapDegrees(hi)
	return func(_ *world.Tx, t Target) bool {
		rotated, ok := t.(interface{ Rotation() cube.Rotation })
		if !ok {
			return false
		}
		v := rotated.Rotation().Yaw()
		if pitch {
			v = rotated.Rotation().Pitch()
		}
		v = wrapDegrees(v)
		if lo > hi {
			return v >= lo || v <= hi
		}
		return v >= lo && v <= hi
	}
}

// parseSelectorScores parses the scores option: {objective=range,...}.
func parseSelectorScores(value string) (map[string]selectorRange, error) {
	if !strings.HasPrefix(value, "{") || !strings.HasSuffix(value, "}") {
		return nil, fmt.Errorf("scores must be enclosed in braces")
	}
	expected := make(map[string]selectorRange)
	for _, entry := range splitSelectorOptions(value[1 : len(value)-1]) {
		name, bounds, ok := strings.Cut(entry, "=")
		if !ok {
			return nil, fmt.Errorf("score %q has no range", entry)
		}
		r, err := parseIntRange(strings.TrimSpace(bounds))
		if err != nil {
			return nil, err
		}
		expected[strings.TrimSpace(name)] = r
	}
	return expected, nil
}

const maxNBTMatchDepth = 32

// nbtContains ports NbtUtils.compareNbt with partial list matching: every
// tag of expected must be present in actual with the same type and value,
// and every element of an expected list must match some actual element.
func nbtContains(expected, actual any) bool {
	return nbtContainsDepth(expected, actual, 0)
}

func nbtContainsDepth(expected, actual any, depth int) bool {
	if depth > maxNBTMatchDepth {
		return false
	}
	if expected == nil {
		return true
	}
	if actual == nil {
		return false
	}
	expected, actual = nbtTag(expected), nbtTag(actual)
	if reflect.TypeOf(expected) != reflect.TypeOf(actual) && !(nbtIsList(expected) && nbtIsList(actual)) {
		return false
	}
	switch want := expected.(type) {
	case map[string]any:
		got := actual.(map[string]any)
		if len(got) < len(want) {
			return false
		}
		for key, value := range want {
			if !nbtContainsDepth(value, got[key], depth+1) {
				return false
			}
		}
		return true
	case []uint8, []int32, []int64:
		return reflect.DeepEqual(expected, actual)
	}
	if nbtIsList(expected) {
		want, got := reflect.ValueOf(expected), reflect.ValueOf(actual)
		if want.Len() == 0 {
			return got.Len() == 0
		}
		if got.Len() < want.Len() {
			return false
		}
		elems := nbtElements(got)
		for i := range want.Len() {
			if !slices.ContainsFunc(elems, func(v any) bool { return nbtContainsDepth(want.Index(i).Interface(), v, depth+1) }) {
				return false
			}
		}
		return true
	}
	return expected == actual
}

// nbtTag folds the Go types of one NBT tag: bytes are uint8 whether signed
// or a bool.
func nbtTag(v any) any {
	switch v := v.(type) {
	case bool:
		if v {
			return uint8(1)
		}
		return uint8(0)
	case int8:
		return uint8(v)
	case []int8:
		b := make([]uint8, len(v))
		for i, x := range v {
			b[i] = uint8(x)
		}
		return b
	}
	return v
}

// nbtIsList reports a list tag: any slice other than the byte, int and long
// array tags.
func nbtIsList(v any) bool {
	switch v.(type) {
	case []uint8, []int32, []int64:
		return false
	}
	kind := reflect.TypeOf(v).Kind()
	return kind == reflect.Slice || kind == reflect.Array
}

func nbtElements(list reflect.Value) []any {
	elements := make([]any, list.Len())
	for i := range elements {
		elements[i] = list.Index(i).Interface()
	}
	return elements
}

// scoreboardOf returns the scoreboard selectors query, if any.
func scoreboardOf(tx *world.Tx) *scoreboard.Model {
	if tx == nil {
		return nil
	}
	return tx.World().Scoreboard()
}

// selectorScope classifies where a parsed selector searches for candidates.
type selectorScope uint8

const (
	// scopeSelf selects the executor of the command (@s).
	scopeSelf selectorScope = iota
	// scopeNamed selects one player by name or one entity by UUID.
	scopeNamed
	// scopeWorld searches only the context world (x, y, z, dx, dy, dz, distance).
	scopeWorld
	// scopePlayers searches online players in join order.
	scopePlayers
	// scopeEntities searches all entities across every world, overworld first.
	scopeEntities
)

// Java EntityArgument parse-time refusals (§1.4).
const (
	errNotSingleEntity    = selectorError("Only one entity is allowed, but the provided selector allows more than one")
	errNotSinglePlayer    = selectorError("Only one player is allowed, but the provided selector allows more than one")
	errOnlyPlayersAllowed = selectorError("Only players may be affected by this command, but the provided selector includes entities")
)

// entitySelector holds the parsed Java EntitySelectorOptions that have
// Bedrock-side state: position/volume/distance, rotation, type and type tags,
// name, tag, team, scores, nbt, gamemode, level, limit and sort. Predicates
// and advancements belong to datapacks, which are not supported.
type entitySelector struct {
	kind             byte
	name             string
	entityUUID       uuid.UUID
	hasUUID          bool
	origin           mgl64.Vec3
	volume           *mgl64.Vec3
	distance         selectorRange
	level            selectorRange
	limit            int
	sort             string
	worldLimited     bool
	includesEntities bool
	playersOnly      bool
	filters          []func(*world.Tx, Target) bool
}

// scope returns the candidate scope of the selector. @s ignores world limits.
func (s *entitySelector) scope() selectorScope {
	switch {
	case s.kind == 's':
		return scopeSelf
	case s.name != "" || s.hasUUID:
		return scopeNamed
	case s.worldLimited:
		return scopeWorld
	case !s.includesEntities:
		return scopePlayers
	default:
		return scopeEntities
	}
}

// bounded reports whether cross-world resolution must gather candidates before
// acting: any non-arbitrary sort or explicit/default limit requires a global
// sort/limit pass. Single self/named selectors never need two rounds.
func (s *entitySelector) bounded() bool {
	if s.kind == 's' || s.name != "" || s.hasUUID {
		return false
	}
	return s.sort != "arbitrary" || s.limit != math.MaxInt
}

// single reports whether the selector can match at most one target.
func (s *entitySelector) single() bool {
	return s.kind == 's' || s.name != "" || s.hasUUID || s.limit <= 1
}

// validateKind checks Java EntityArgument.parse constraints (single and
// playersOnly) against the parsed selector.
func (s *entitySelector) validateKind(playersOnly, single bool) error {
	if single && !s.single() {
		if playersOnly {
			return errNotSinglePlayer
		}
		return errNotSingleEntity
	}
	if playersOnly && s.includesEntities && s.kind != 's' {
		return errOnlyPlayersAllowed
	}
	s.playersOnly = playersOnly
	return nil
}

// parseSelectorInput parses a selector (@...), entity UUID, or player name and
// validates it against the argument kind constraints without needing a tx.
func parseSelectorInput(text string, src Source, playersOnly, single bool) (*entitySelector, error) {
	var (
		s   *entitySelector
		err error
	)
	if strings.HasPrefix(text, "@") {
		s, err = parseSelector(text, src)
		if err != nil {
			return nil, err
		}
	} else {
		s = parseNameOrUUID(text, src)
	}
	if err := s.validateKind(playersOnly, single); err != nil {
		return nil, err
	}
	return s, nil
}

// parseNameOrUUID parses a non-@ target token as a hyphenated UUID (Java
// UUID.fromString) or a player name.
func parseNameOrUUID(text string, src Source) *entitySelector {
	var origin mgl64.Vec3
	if src != nil {
		origin = src.Position()
	}
	s := &entitySelector{origin: origin, sort: "arbitrary", limit: 1}
	if len(text) == 36 && strings.Count(text, "-") == 4 {
		if id, err := uuid.Parse(text); err == nil {
			s.entityUUID, s.hasUUID, s.includesEntities = id, true, true
			return s
		}
	}
	s.name = text
	return s
}

func (s *entitySelector) filter(negate bool, f func(*world.Tx, Target) bool) {
	if negate {
		s.filters = append(s.filters, func(tx *world.Tx, t Target) bool { return !f(tx, t) })
		return
	}
	s.filters = append(s.filters, f)
}

// splitSelectorOptions splits on top-level commas, keeping nested braces and
// quoted names intact.
func splitSelectorOptions(body string) []string {
	var options []string
	depth, quoted, start := 0, false, 0
	for i, r := range body {
		switch {
		case r == '"':
			quoted = !quoted
		case quoted:
		case r == '{' || r == '[':
			depth++
		case r == '}' || r == ']':
			depth--
		case r == ',' && depth == 0:
			options = append(options, body[start:i])
			start = i + 1
		}
	}
	if strings.TrimSpace(body[start:]) != "" {
		options = append(options, body[start:])
	}
	return options
}

func selectorName(t Target) string {
	if named, ok := t.(NamedTarget); ok {
		return named.Name()
	}
	if tagged, ok := t.(interface{ NameTag() string }); ok {
		return tagged.NameTag()
	}
	return ""
}

// isPlayerTarget reports whether t is a player entity (or, for non-entity test
// targets, implements NamedTarget).
func isPlayerTarget(t Target) bool {
	if e, ok := t.(world.Entity); ok {
		return e.H().Type().EncodeEntity() == "minecraft:player"
	}
	_, ok := t.(NamedTarget)
	return ok
}

func (s *entitySelector) matches(tx *world.Tx, t Target) bool {
	pos := t.Position()
	if !s.distance.contains(pos.Sub(s.origin).Len()) {
		return false
	}
	if s.volume != nil {
		lo := s.origin
		hi := s.origin.Add(*s.volume)
		for i := range 3 {
			l, h := min(lo[i], hi[i]), max(lo[i], hi[i])+1
			if pos[i] < l || pos[i] > h {
				return false
			}
		}
	}
	if s.level.set {
		levelled, ok := t.(interface{ ExperienceLevel() int })
		if !ok || !s.level.contains(float64(levelled.ExperienceLevel())) {
			return false
		}
	}
	for _, f := range s.filters {
		if !f(tx, t) {
			return false
		}
	}
	return true
}

// selectTargets applies EntitySelector.findEntities: filter, sort, then limit.
func (s *entitySelector) selectTargets(src Source, tx *world.Tx, entities []Target, players []NamedTarget) []Target {
	var candidates []Target
	switch s.kind {
	case 's':
		self, ok := executor(src)
		if !ok {
			return nil
		}
		candidates = []Target{self}
	case 'e', 'n':
		candidates = entities
	default:
		for _, p := range players {
			candidates = append(candidates, p)
		}
	}
	result := make([]Target, 0, len(candidates))
	for _, t := range candidates {
		if s.matches(tx, t) {
			result = append(result, t)
		}
	}
	return s.sortAndLimitTargets(result)
}

// matchesTarget enforces the argument kind's players-only constraint (such as
// @s in a Players argument) in addition to s.matches.
func (s *entitySelector) matchesTarget(tx *world.Tx, t Target) bool {
	if s.playersOnly && !isPlayerTarget(t) {
		return false
	}
	return s.matches(tx, t)
}

// sortAndLimitTargets sorts result according to s.sort and truncates to s.limit.
func (s *entitySelector) sortAndLimitTargets(result []Target) []Target {
	switch s.sort {
	case "nearest":
		slices.SortStableFunc(result, func(a, b Target) int {
			return cmp.Compare(a.Position().Sub(s.origin).Len(), b.Position().Sub(s.origin).Len())
		})
	case "furthest":
		slices.SortStableFunc(result, func(a, b Target) int {
			return cmp.Compare(b.Position().Sub(s.origin).Len(), a.Position().Sub(s.origin).Len())
		})
	case "random":
		rand.Shuffle(len(result), func(i, j int) { result[i], result[j] = result[j], result[i] })
	}
	if len(result) > s.limit {
		result = result[:s.limit]
	}
	return result
}

// selectedCandidate is a Round-1 match of a bounded cross-world selector.
type selectedCandidate struct {
	worldIdx int
	localIdx int
	handle   *world.EntityHandle
	pos      mgl64.Vec3
}

// sortAndLimitCandidates orders candidates across dimensions (Java compares
// coordinates only, ignoring dimension) and truncates to s.limit.
func (s *entitySelector) sortAndLimitCandidates(candidates []selectedCandidate) []selectedCandidate {
	slices.SortFunc(candidates, func(a, b selectedCandidate) int {
		if c := cmp.Compare(a.worldIdx, b.worldIdx); c != 0 {
			return c
		}
		return cmp.Compare(a.localIdx, b.localIdx)
	})
	switch s.sort {
	case "nearest":
		slices.SortStableFunc(candidates, func(a, b selectedCandidate) int {
			return cmp.Compare(a.pos.Sub(s.origin).Len(), b.pos.Sub(s.origin).Len())
		})
	case "furthest":
		slices.SortStableFunc(candidates, func(a, b selectedCandidate) int {
			return cmp.Compare(b.pos.Sub(s.origin).Len(), a.pos.Sub(s.origin).Len())
		})
	case "random":
		rand.Shuffle(len(candidates), func(i, j int) { candidates[i], candidates[j] = candidates[j], candidates[i] })
	}
	if len(candidates) > s.limit {
		candidates = candidates[:s.limit]
	}
	return candidates
}
