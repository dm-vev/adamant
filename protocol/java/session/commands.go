package session

import (
	"maps"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/dm-vev/adamant/net/java/proto/v777"
	"github.com/dm-vev/adamant/protocol/java/internal/javadata"
	"github.com/dm-vev/adamant/server/cmd"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
)

func (s *Session) sendCommands(_ *world.Tx, c Controllable) {
	if c == nil {
		return
	}
	s.writePacket(buildCommandsPacket(s.table(), cmd.Commands(), c))
}

type commandNodeBuilder struct {
	entries []v777.CommandNodeEntry
	edges   map[int32]map[string]int32
}

func newCommandNodeBuilder() *commandNodeBuilder {
	return &commandNodeBuilder{
		entries: []v777.CommandNodeEntry{{Flags: v777.CmdNodeRoot}},
		edges:   make(map[int32]map[string]int32),
	}
}

func (b *commandNodeBuilder) ensureChild(parent int32, key string, entry v777.CommandNodeEntry) int32 {
	byKey := b.edges[parent]
	if byKey == nil {
		byKey = make(map[string]int32)
		b.edges[parent] = byKey
	}
	if existing, ok := byKey[key]; ok {
		b.entries[existing].Flags |= entry.Flags & v777.CmdFlagExecutable
		return existing
	}
	idx := int32(len(b.entries))
	b.entries = append(b.entries, entry)
	b.entries[parent].Children = append(b.entries[parent].Children, idx)
	byKey[key] = idx
	return idx
}

func buildCommandsPacket(data *javadata.Table, commands map[string]cmd.Command, src cmd.Source) *v777.PlayS2CCommandsPacket {
	if data == nil {
		data = javadata.Latest()
	}
	b := newCommandNodeBuilder()
	cmdNodes := make(map[string]int32)
	names := slices.Sorted(maps.Keys(commands))

	for _, key := range names {
		c := commands[key]
		if c.Name() != key || len(c.Runnables(src)) == 0 {
			continue
		}
		cmdIdx := b.ensureChild(0, "lit:"+c.Name(), v777.CommandNodeEntry{
			Flags: v777.CmdNodeLiteral,
			Name:  c.Name(),
		})
		cmdNodes[c.Name()] = cmdIdx

		overloads := c.Params(src)
		if len(overloads) == 0 {
			b.entries[cmdIdx].Flags |= v777.CmdFlagExecutable
		}
		for _, overload := range overloads {
			appendCommandOverload(data, b, cmdIdx, overload)
		}
	}

	for _, key := range names {
		c := commands[key]
		if c.Name() != key {
			continue
		}
		targetIdx, ok := cmdNodes[c.Name()]
		if !ok {
			continue
		}
		for _, alias := range c.Aliases() {
			if alias == "" || alias == c.Name() {
				continue
			}
			if _, taken := b.edges[0]["lit:"+alias]; taken {
				continue
			}
			b.ensureChild(0, "lit:"+alias, v777.CommandNodeEntry{
				Flags:        v777.CmdNodeLiteral | v777.CmdFlagRedirect | (b.entries[targetIdx].Flags & v777.CmdFlagExecutable),
				RedirectNode: targetIdx,
				Name:         alias,
			})
		}
	}

	return &v777.PlayS2CCommandsPacket{
		Entries:   b.entries,
		RootIndex: 0,
	}
}

func appendCommandOverload(data *javadata.Table, b *commandNodeBuilder, parent int32, overload []cmd.ParamInfo) {
	if len(overload) == 0 {
		b.entries[parent].Flags |= v777.CmdFlagExecutable
		return
	}
	cur := parent
	for i, p := range overload {
		if p.Optional {
			b.entries[cur].Flags |= v777.CmdFlagExecutable
		}
		entry, edgeKey := paramToCommandNode(data, p)
		if i == len(overload)-1 {
			entry.Flags |= v777.CmdFlagExecutable
		}
		if _, exists := b.edges[cur][edgeKey]; !exists && (entry.Flags&v777.CmdNodeArgument) != 0 {
			entry.Name = uniqueSiblingArgName(b, cur, entry.Name, p.Value)
		}
		cur = b.ensureChild(cur, edgeKey, entry)
	}
}

func uniqueSiblingArgName(b *commandNodeBuilder, parent int32, name string, val any) string {
	taken := func(cand string) bool {
		for _, childIdx := range b.entries[parent].Children {
			if b.entries[childIdx].Name == cand {
				return true
			}
		}
		return false
	}
	if !taken(name) {
		return name
	}
	if enum, ok := val.(cmd.Enum); ok {
		if t := sanitizeCommandNodeName(enum.Type()); t != "" && !taken(t) {
			return t
		}
	}
	for i := 2; ; i++ {
		cand := name + "_" + strconv.Itoa(i)
		if !taken(cand) {
			return cand
		}
	}
}

func sanitizeCommandNodeName(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' {
			b.WriteRune(r)
		} else if r == ' ' || r == '-' {
			b.WriteByte('_')
		}
	}
	return b.String()
}

func paramToCommandNode(data *javadata.Table, p cmd.ParamInfo) (v777.CommandNodeEntry, string) {
	if _, isSub := p.Value.(cmd.SubCommand); isSub {
		return v777.CommandNodeEntry{
			Flags: v777.CmdNodeLiteral,
			Name:  p.Name,
		}, "lit:" + p.Name
	}
	props, suggestAskServer := commandArgumentProps(data, p.Value)
	flags := v777.CmdNodeArgument
	suggType := ""
	if suggestAskServer {
		flags |= v777.CmdFlagCustomSuggestions
		suggType = "minecraft:ask_server"
	}
	key := "arg:" + p.Name + ":" + suggType + ":" + string(rune(props.ParserID)) + ":" + string(rune(props.StringMode)) + ":" + string(rune(props.EntityFlag))
	return v777.CommandNodeEntry{
		Flags:           flags,
		Name:            p.Name,
		Argument:        props,
		SuggestionsType: suggType,
	}, key
}

func commandArgumentProps(data *javadata.Table, val any) (v777.CommandArgumentProperties, bool) {
	is264 := data != nil && data.Protocol() >= 778
	switch v := val.(type) {
	case bool:
		name := "brigadier:bool"
		if is264 {
			name = "minecraft:bool"
		}
		return v777.CommandArgumentProperties{ParserID: cmdArgParserID(data, name)}, false
	case int, int8, int16, int32, uint, uint8, uint16, uint32:
		name := "brigadier:integer"
		if is264 {
			name = "minecraft:integer"
		}
		return v777.CommandArgumentProperties{ParserID: cmdArgParserID(data, name)}, false
	case int64, uint64:
		name := "brigadier:long"
		if is264 {
			name = "minecraft:long"
		}
		return v777.CommandArgumentProperties{ParserID: cmdArgParserID(data, name)}, false
	case float32:
		name := "brigadier:float"
		if is264 {
			name = "minecraft:float"
		}
		return v777.CommandArgumentProperties{ParserID: cmdArgParserID(data, name)}, false
	case float64:
		name := "brigadier:double"
		if is264 {
			name = "minecraft:double"
		}
		return v777.CommandArgumentProperties{ParserID: cmdArgParserID(data, name)}, false
	case cmd.Varargs:
		if is264 {
			return v777.CommandArgumentProperties{ParserID: cmdArgParserID(data, "minecraft:greedy_string")}, false
		}
		return v777.CommandArgumentProperties{
			ParserID:   cmdArgParserID(data, "brigadier:string"),
			StringMode: 2,
		}, false
	case mgl64.Vec3:
		return v777.CommandArgumentProperties{ParserID: cmdArgParserID(data, "minecraft:vec3")}, false
	case []cmd.Target, cmd.Entities:
		return v777.CommandArgumentProperties{ParserID: cmdArgParserID(data, "minecraft:entity"), EntityFlag: 0x00}, false
	case cmd.OneEntity:
		return v777.CommandArgumentProperties{ParserID: cmdArgParserID(data, "minecraft:entity"), EntityFlag: 0x01}, false
	case cmd.Players:
		return v777.CommandArgumentProperties{ParserID: cmdArgParserID(data, "minecraft:entity"), EntityFlag: 0x02}, false
	case cmd.OnePlayer:
		return v777.CommandArgumentProperties{ParserID: cmdArgParserID(data, "minecraft:entity"), EntityFlag: 0x03}, false
	case cmd.Enum:
		switch v.Type() {
		case "Item":
			return v777.CommandArgumentProperties{ParserID: cmdArgParserID(data, "minecraft:item_stack")}, false
		case "Block":
			return v777.CommandArgumentProperties{ParserID: cmdArgParserID(data, "minecraft:block_state")}, false
		}
		if is264 {
			return v777.CommandArgumentProperties{ParserID: cmdArgParserID(data, "minecraft:word")}, true
		}
		return v777.CommandArgumentProperties{
			ParserID:   cmdArgParserID(data, "brigadier:string"),
			StringMode: 0,
		}, true
	default:
		if is264 {
			return v777.CommandArgumentProperties{ParserID: cmdArgParserID(data, "minecraft:word")}, false
		}
		return v777.CommandArgumentProperties{
			ParserID:   cmdArgParserID(data, "brigadier:string"),
			StringMode: 0,
		}, false
	}
}

func cmdArgParserID(data *javadata.Table, name string) int32 {
	if data == nil {
		data = javadata.Latest()
	}
	if id, ok := data.RegistryID("minecraft:command_argument_type", name); ok {
		return id
	}
	if data.Protocol() >= 778 {
		return 62 // minecraft:word
	}
	return 5 // brigadier:string
}

func utf16Len(s string) int32 {
	return int32(len(utf16.Encode([]rune(s))))
}

const maxSuggestionCommandLen = 512

func (s *Session) handleCommandSuggestion(pk *v777.PlayC2SCommandSuggestionPacket, _ *world.Tx, c Controllable) {
	if c == nil || len(pk.Command) > maxSuggestionCommandLen {
		return
	}
	if !s.suggestLimit.allow(time.Now(), 10, 20) {
		return
	}
	rawFull := pk.Command
	rest := rawFull
	slashOffset := 0
	if strings.HasPrefix(rest, "/") {
		rest = rest[1:]
		slashOffset = 1
	}
	trimmed := strings.TrimLeft(rest, " \t")
	cmdByteStart := slashOffset + (len(rest) - len(trimmed))
	trailingSpace := len(trimmed) > 0 && strings.TrimRight(trimmed, " \t") != trimmed
	commands := cmd.Commands()
	tokens := strings.Fields(trimmed)

	var start, length int32
	var candidates []string
	if len(tokens) == 0 || (len(tokens) == 1 && !trailingSpace) {
		var token string
		if len(tokens) == 1 {
			token = tokens[0]
		}
		start = utf16Len(rawFull[:cmdByteStart])
		length = utf16Len(token)
		candidates = completeCommandNames(commands, c, strings.ToLower(token))
	} else {
		cmdName := strings.ToLower(tokens[0])
		argIdx := len(tokens) - 1
		prefix := ""
		if trailingSpace {
			start = utf16Len(rawFull)
		} else {
			argIdx--
			prefix = tokens[len(tokens)-1]
			byteStart := strings.LastIndex(rawFull, prefix)
			if byteStart < 0 {
				byteStart = max(0, len(rawFull)-len(prefix))
			}
			start = utf16Len(rawFull[:byteStart])
			length = utf16Len(prefix)
		}
		if cm, ok := commands[cmdName]; ok {
			candidates = s.completeCommandArg(cm, c, tokens[1:], argIdx, prefix)
		}
	}

	entries := make([]v777.CommandSuggestionEntry, len(candidates))
	for i, text := range candidates {
		entries[i] = v777.CommandSuggestionEntry{Text: text}
	}
	s.writePacket(&v777.PlayS2CCommandSuggestionsPacket{
		RequestID:   pk.TransactionID,
		Start:       start,
		Length:      length,
		Suggestions: entries,
	})
}

func completeCommandNames(commands map[string]cmd.Command, src cmd.Source, prefix string) []string {
	seen := make(map[string]struct{})
	for alias, cm := range commands {
		if len(cm.Runnables(src)) == 0 {
			continue
		}
		if strings.HasPrefix(strings.ToLower(alias), prefix) {
			seen[alias] = struct{}{}
		}
	}
	out := slices.Collect(maps.Keys(seen))
	sort.Strings(out)
	return out
}

func paramTokenWidth(v any) int {
	if _, ok := v.(mgl64.Vec3); ok {
		return 3
	}
	return 1
}

func (s *Session) completeCommandArg(cm cmd.Command, c Controllable, args []string, argIdx int, prefix string) []string {
	if argIdx < 0 {
		return nil
	}
	seen := make(map[string]struct{})
	lowPrefix := strings.ToLower(prefix)
	for _, overload := range cm.Params(c) {
		tokPos := 0
		paramIdx := -1
		for i, p := range overload {
			w := paramTokenWidth(p.Value)
			if argIdx >= tokPos && argIdx < tokPos+w {
				paramIdx = i
				break
			}
			tokPos += w
		}
		if paramIdx < 0 {
			continue
		}
		if !overloadPrefixMatches(overload[:paramIdx], args, c) {
			continue
		}
		p := overload[paramIdx]
		switch v := p.Value.(type) {
		case cmd.SubCommand:
			if strings.HasPrefix(strings.ToLower(p.Name), lowPrefix) {
				seen[p.Name] = struct{}{}
			}
		case cmd.Enum:
			for _, opt := range v.Options(c) {
				if strings.HasPrefix(strings.ToLower(opt), lowPrefix) {
					seen[opt] = struct{}{}
				}
			}
		case bool:
			for _, opt := range []string{"true", "false"} {
				if strings.HasPrefix(opt, lowPrefix) {
					seen[opt] = struct{}{}
				}
			}
		case []cmd.Target, cmd.Entities, cmd.OneEntity, cmd.Players, cmd.OnePlayer:
			s.addSelectorSuggestions(seen, lowPrefix, v)
		}
	}
	out := slices.Collect(maps.Keys(seen))
	sort.Strings(out)
	return out
}

func overloadPrefixMatches(prefixParams []cmd.ParamInfo, typedArgs []string, src cmd.Source) bool {
	tokPos := 0
	for _, p := range prefixParams {
		w := paramTokenWidth(p.Value)
		if tokPos+w > len(typedArgs) {
			return false
		}
		arg := strings.ToLower(typedArgs[tokPos])
		switch v := p.Value.(type) {
		case cmd.SubCommand:
			if arg != strings.ToLower(p.Name) {
				return false
			}
		case cmd.Enum:
			matched := false
			strippedArg := strings.TrimPrefix(arg, "minecraft:")
			for _, opt := range v.Options(src) {
				lowOpt := strings.ToLower(opt)
				if lowOpt == arg || strings.TrimPrefix(lowOpt, "minecraft:") == strippedArg {
					matched = true
					break
				}
			}
			if !matched {
				return false
			}
		}
		tokPos += w
	}
	return true
}

func (s *Session) addSelectorSuggestions(seen map[string]struct{}, lowPrefix string, v any) {
	if r := s.roster(); r != nil {
		for _, p := range r.Players() {
			if strings.HasPrefix(strings.ToLower(p.Identity.Name), lowPrefix) {
				seen[p.Identity.Name] = struct{}{}
			}
		}
	}
	selectors := []string{"@s", "@a", "@p", "@r"}
	switch v.(type) {
	case []cmd.Target, cmd.Entities, cmd.OneEntity:
		selectors = append(selectors, "@e")
	}
	for _, sel := range selectors {
		if strings.HasPrefix(sel, lowPrefix) {
			seen[sel] = struct{}{}
		}
	}
}
