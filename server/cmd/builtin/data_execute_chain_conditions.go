package builtin

import (
	"fmt"
	"slices"
	"strings"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/cmd"
	"github.com/dm-vev/adamant/server/world"
)

// executeConditional is `if <condition>` and, for unless, `unless
// <condition>`. A condition that ends the chain reports its result as Java
// does, and one that fails ends the branch.
func executeConditional(s *executeStep, unless bool) bool {
	if len(s.words) < 2 {
		s.error(errExecuteSyntax)
		return false
	}
	condWords := s.words[1:]
	switch condWords[0] {
	case "entity":
		return executeConditionalEntity(s, unless)
	case "score":
		return executeConditionalScore(s, unless)
	}
	count, used, err := executeCondition(condWords, s.src, s.ctx, s.tx)
	if err != nil {
		s.error(err)
		return false
	}
	return finishConditionalSync(s, unless, count, s.words[1+used:])
}

func finishConditionalSync(s *executeStep, unless bool, count int, rest []string) bool {
	pass := count > 0
	if unless {
		pass, count = !pass, 1
	}
	s.words = rest
	if len(rest) == 0 {
		s.markRan()
		if !pass {
			s.forks.mu.Lock()
			s.out.Error("Test failed")
			s.forks.mu.Unlock()
			return false
		}
		s.setResult(count)
		s.printf("Test passed")
		for i := len(s.stores) - 1; i >= 0; i-- {
			s.stores[i].call(true, count)
		}
		return false
	}
	if !pass {
		s.suppressEmpty()
	}
	return pass
}

func executeConditionalEntity(s *executeStep, unless bool) bool {
	if len(s.words) < 3 {
		s.error(errExecuteSyntax)
		return false
	}
	rest := slices.Clone(s.words[3:])
	sel, err := cmd.ParseEntities(s.words[2], s.at())
	if err != nil {
		return finishConditionalSync(s, unless, 0, rest)
	}
	baseCtx := stripExecuteEntity(s.ctx)
	eyeHeight := s.eyeHeight
	stores := slices.Clone(s.stores)
	forks := s.forks
	outcome := s.outcome
	depth := s.depth
	outcome.add()
	addStores(stores)
	cmd.ForEach(s.at(), s.out, s.tx, sel,
		func(_ *world.Tx, _ cmd.Target) int { return 1 },
		func(nSrc cmd.Source, out *cmd.Output, tx *world.Tx, rs []cmd.Result[int]) {
			defer outcome.done()
			defer doneStores(stores)
			step := &executeStep{
				src: unwrapContextSource(nSrc), ctx: resolveExecuteCtx(baseCtx, tx),
				eyeHeight: eyeHeight, stores: stores, out: out, tx: tx, forks: forks, outcome: outcome, depth: depth,
			}
			if finishConditionalSync(step, unless, len(rs), rest) {
				executeChainStep(step.src, step.ctx, step.eyeHeight, step.stores, step.words, out, tx, forks, depth, outcome)
			}
		},
	)
	return false
}

func executeConditionalScore(s *executeStep, unless bool) bool {
	words := s.words[1:]
	if len(words) < 5 {
		s.error(errExecuteSyntax)
		return false
	}
	m := s.tx.World().Scoreboard()
	baseCtx := stripExecuteEntity(s.ctx)
	eyeHeight := s.eyeHeight
	stores := slices.Clone(s.stores)
	forks := s.forks
	outcome := s.outcome
	depth := s.depth
	wordsCopy := slices.Clone(words)
	outcome.add()
	addStores(stores)
	resolveScoreHolders(wordsCopy[1], s.at(), s.out, s.tx, m, func(nSrc cmd.Source, out *cmd.Output, tx *world.Tx, holders []string, err error) {
		defer outcome.done()
		defer doneStores(stores)
		step := &executeStep{
			src: unwrapContextSource(nSrc), ctx: resolveExecuteCtx(baseCtx, tx),
			eyeHeight: eyeHeight, stores: stores, out: out, tx: tx, forks: forks, outcome: outcome, depth: depth,
		}
		if err != nil || len(holders) != 1 {
			step.error(errExecuteSyntax)
			return
		}
		value, exists := m.Score(wordsCopy[2], holders[0])
		if wordsCopy[3] == "matches" {
			count := boolCount(exists && scoreRangeMatches(value, wordsCopy[4]))
			if finishConditionalSync(step, unless, count, wordsCopy[5:]) {
				executeChainStep(step.src, step.ctx, step.eyeHeight, step.stores, step.words, out, tx, forks, depth, outcome)
			}
			return
		}
		if len(wordsCopy) < 6 {
			step.error(errExecuteSyntax)
			return
		}
		compare, ok := scoreComparisons[wordsCopy[3]]
		if !ok {
			step.error(errExecuteSyntax)
			return
		}
		outcome.add()
		addStores(stores)
		resolveScoreHolders(wordsCopy[4], step.at(), out, tx, m, func(nSrc2 cmd.Source, out2 *cmd.Output, tx2 *world.Tx, others []string, err2 error) {
			defer outcome.done()
			defer doneStores(stores)
			step2 := &executeStep{
				src: unwrapContextSource(nSrc2), ctx: resolveExecuteCtx(baseCtx, tx2),
				eyeHeight: eyeHeight, stores: stores, out: out2, tx: tx2, forks: forks, outcome: outcome, depth: depth,
			}
			if err2 != nil || len(others) != 1 {
				step2.error(errExecuteSyntax)
				return
			}
			other, hasOther := m.Score(wordsCopy[5], others[0])
			count := boolCount(exists && hasOther && compare(value, other))
			if finishConditionalSync(step2, unless, count, wordsCopy[6:]) {
				executeChainStep(step2.src, step2.ctx, step2.eyeHeight, step2.stores, step2.words, out2, tx2, forks, depth, outcome)
			}
		})
	})
	return false
}

// executeTest is an if or unless predicate as its condition works on it: the
// words from its keyword on, the source and the context of the branch.
type executeTest struct {
	words []string
	src   cmd.Source
	ctx   cmd.ExecutionContext
	tx    *world.Tx
	at    cmd.Source
}

// executeConditionFn evaluates the predicate and returns Java's match count
// (entities matched, blocks matched or 1/0) and the words it consumed.
type executeConditionFn func(t executeTest) (count, used int, err error)

// executeConditions are the synchronous predicates of if and unless by keyword.
var executeConditions = map[string]executeConditionFn{
	"loaded":    conditionLoaded,
	"block":     conditionBlock,
	"dimension": conditionDimension,
	"biome":     conditionBiome,
	"blocks":    conditionBlocks,
}

// executeCondition evaluates a synchronous if/unless predicate and returns
// Java's match count and the words consumed.
func executeCondition(words []string, src cmd.Source, ctx cmd.ExecutionContext, tx *world.Tx) (int, int, error) {
	if len(words) == 0 {
		return 0, 0, errExecuteSyntax
	}
	condition, ok := executeConditions[words[0]]
	if !ok {
		return 0, 0, fmt.Errorf("unknown execute condition '%s'", words[0])
	}
	return condition(executeTest{words: words, src: src, ctx: ctx, tx: tx, at: cmd.WithContext(src, ctx)})
}

// boolCount is Java's match count of a predicate that holds or does not.
func boolCount(ok bool) int {
	if ok {
		return 1
	}
	return 0
}

// blockPos resolves three coordinates to the position of a block.
func (t executeTest) blockPos(args []string) (cube.Pos, error) {
	pos, err := cmd.ResolveCoordinates(args, t.at)
	return cube.PosFromVec3(pos), err
}

// conditionLoaded is `loaded <x> <y> <z>`.
func conditionLoaded(t executeTest) (int, int, error) {
	if len(t.words) < 4 {
		return 0, 0, errExecuteSyntax
	}
	pos, err := t.blockPos(t.words[1:4])
	if err != nil {
		return 0, 0, err
	}
	_, loaded := t.tx.BlockLoaded(pos)
	return boolCount(loaded), 4, nil
}

// conditionBlock is `block <x> <y> <z> <block>`.
func conditionBlock(t executeTest) (int, int, error) {
	if len(t.words) < 5 {
		return 0, 0, errExecuteSyntax
	}
	pos, err := t.blockPos(t.words[1:4])
	if err != nil {
		return 0, 0, err
	}
	match, err := blockMatches(t.tx, pos, t.words[4])
	return boolCount(match), 5, err
}

// conditionDimension is `dimension <dimension>`.
func conditionDimension(t executeTest) (int, int, error) {
	if len(t.words) < 2 {
		return 0, 0, errExecuteSyntax
	}
	w, ok := dimensionWorld(t.words[1])
	return boolCount(ok && w == t.ctx.World), 2, nil
}

// conditionBiome is `biome <x> <y> <z> <biome>`.
func conditionBiome(t executeTest) (int, int, error) {
	if len(t.words) < 5 {
		return 0, 0, errExecuteSyntax
	}
	pos, err := t.blockPos(t.words[1:4])
	if err != nil {
		return 0, 0, err
	}
	if !t.tx.ChunkLoaded(world.ChunkPosition(pos)) {
		return 0, 5, fmt.Errorf("that position is not loaded")
	}
	want := strings.TrimPrefix(t.words[4], "minecraft:")
	return boolCount(world.CanonicalBiomeName(t.tx.Biome(pos)) == want), 5, nil
}

// conditionBlocks is `blocks <start> <end> <destination> (all|masked)`: the
// number of blocks of the region that the destination repeats, none if one
// differs.
func conditionBlocks(t executeTest) (int, int, error) {
	if len(t.words) < 11 {
		return 0, 0, errExecuteSyntax
	}
	var corners [3]cube.Pos
	for i := range corners {
		pos, err := t.blockPos(t.words[1+3*i : 4+3*i])
		if err != nil {
			return 0, 0, err
		}
		corners[i] = pos
	}
	lo, hi := cube.Min(corners[0], corners[1]), cube.Max(corners[0], corners[1])
	if _, ok := boxVolumeWithin(lo, hi, t.tx.World().GameRuleInt("max_block_modifications")); !ok {
		return 0, 0, fmt.Errorf("too many blocks in the specified area")
	}
	destHi, fits := posAddNoOverflow(corners[2], hi.Sub(lo))
	if !fits || !chunksLoaded(t.tx, lo, hi) || !chunksLoaded(t.tx, corners[2], destHi) {
		return 0, 11, fmt.Errorf("that position is not loaded")
	}
	return regionMatches(t.tx, lo, hi, corners[2], t.words[10] == "masked"), 11, nil
}

// regionMatches counts the blocks of the region from lo to hi that dest
// repeats, and is 0 if one of them differs. Air is skipped if masked.
func regionMatches(tx *world.Tx, lo, hi, dest cube.Pos, masked bool) int {
	count := 0
	for x := lo[0]; x <= hi[0]; x++ {
		for y := lo[1]; y <= hi[1]; y++ {
			for z := lo[2]; z <= hi[2]; z++ {
				p := cube.Pos{x, y, z}
				source := tx.Block(p)
				if masked && isAir(source) {
					continue
				}
				if !sameBlockState(tx.Block(dest.Add(p.Sub(lo))), source) {
					return 0
				}
				count++
			}
		}
	}
	return count
}

// scoreComparisons are the operators of `score <a> <objective> <operator> <b>
// <objective>`.
var scoreComparisons = map[string]func(a, b int) bool{
	"=":  func(a, b int) bool { return a == b },
	">":  func(a, b int) bool { return a > b },
	"<":  func(a, b int) bool { return a < b },
	">=": func(a, b int) bool { return a >= b },
	"<=": func(a, b int) bool { return a <= b },
}
