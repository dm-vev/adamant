package session

import (
	"errors"
	"fmt"
	"math"
	"reflect"
	"sync"
	"time"

	"github.com/dm-vev/adamant/net/bedrock/proto"
	mc "github.com/dm-vev/adamant/net/bedrock/proto/v2259"
	"github.com/dm-vev/adamant/server/block"
	"github.com/dm-vev/adamant/server/entity/effect"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/item/inventory"
	"github.com/dm-vev/adamant/server/item/recipe"
	"github.com/dm-vev/adamant/server/menu"
	"github.com/dm-vev/adamant/server/world"
)

type invSlotKey struct {
	inv  *inventory.Inventory
	slot byte
}

// ItemStackRequestHandler handles the ItemStackRequest packet. It handles the actions done within the
// inventory: each request is a batch of server/menu, whose operations the actions name.
type ItemStackRequestHandler struct {
	currentRequest int32

	changes         map[byte]map[byte]changeInfo
	responseChanges map[int32]map[*inventory.Inventory]map[byte]responseChange
	pendingSlotReqs map[invSlotKey]map[int32]struct{}
	recordedResp    []respUndo

	// batch is the batch of server/menu that the request being handled
	// runs as. Its journal holds the changes the response reports and that
	// a refusal undoes, and its results those of the crafts of the request.
	batch      *menu.Tx
	multiCraft *multiCraft
	autoCraft  *autoCraft

	current       time.Time
	lastPrune     time.Time
	ignoreDestroy bool
}

type respUndo struct {
	reqID   int32
	inv     *inventory.Inventory
	slot    byte
	hadPrev bool
	prev    responseChange
}

const (
	maxResponseChanges            = 256
	maxItemStackRequestsPerPacket = 64
	maxItemStackActionsPerRequest = 64
	maxItemStackActionsPerPacket  = 256
)

// responseChange represents a change in a specific item stack response. It holds the timestamp of the
// response which is used to get rid of changes that the client will have received.
type responseChange struct {
	id        int32
	timestamp time.Time
}

// changeInfo holds information on a slot change initiated by an item stack request: the slot as the response to
// the request reports it.
type changeInfo struct {
	after mc.StackResponseSlotInfo
}

// multiCraft is a special recipe being crafted by the request being handled.
// The craft of the batch keeps the snapshot of its inputs; the session keeps
// the slots the client consumed and the result it named.
type multiCraft struct {
	batch    *menu.MultiCraft
	times    int
	consumed map[byte]int
	result   *mc.StackRequestItem
}

// autoCraft is a recipe-book craft in progress. Its inputs are paid from
// the slots the client names in the Consume actions that follow the
// AutoCraftRecipe action, in the crafting grid or the inventory: BDS
// 1.26.52.3 takes exactly those slots and refuses a craft whose Consume
// actions do not pay for all of its inputs. The craft of the batch keeps
// what is owed and taken; the session keeps the slots the client named.
type autoCraft struct {
	batch    *menu.AutoCraft
	id       uint32
	consumed map[mc.StackRequestSlotInfo]bool
}

// Handle ...
func (h *ItemStackRequestHandler) Handle(p proto.Packet, s *Session, tx *world.Tx, c Controllable) error {
	pk := p.(*mc.ItemStackRequestPacket)
	if len(pk.Requests) > maxItemStackRequestsPerPacket {
		return fmt.Errorf("too many item stack requests in packet: %d", len(pk.Requests))
	}
	totalActions := 0
	for _, req := range pk.Requests {
		if len(req.Actions) > maxItemStackActionsPerRequest {
			return fmt.Errorf("too many actions in item stack request: %d", len(req.Actions))
		}
		totalActions += len(req.Actions)
		if totalActions > maxItemStackActionsPerPacket {
			return fmt.Errorf("too many total item stack actions in packet: %d", totalActions)
		}
	}
	h.current = time.Now()
	h.maybePruneResponseChanges()

	s.inTransaction.Store(true)
	defer s.inTransaction.Store(false)

	for _, req := range pk.Requests {
		if err := h.handleRequest(req, s, tx, c); err != nil {
			// Item stacks being out of sync isn't uncommon, so don't error. Just debug the error and let the
			// revert do its work.
			s.conf.Log.Debug("process packet: ItemStackRequest: resolve item stack request: " + err.Error())
		}
	}
	return nil
}

// handleRequest resolves a single item stack request from the client: each
// action is dispatched by concrete type via handleAction.
func (h *ItemStackRequestHandler) handleRequest(req mc.ItemStackRequest, s *Session, tx *world.Tx, c Controllable) (err error) {
	if len(req.Actions) > maxItemStackActionsPerRequest {
		return fmt.Errorf("too many actions in item stack request: %d", len(req.Actions))
	}
	h.current = time.Now()
	h.maybePruneResponseChanges()
	h.currentRequest = req.RequestID
	h.multiCraft, h.autoCraft = nil, nil
	clear(h.recordedResp)
	h.recordedResp = h.recordedResp[:0]
	h.batch = c.BeginMenu(s.nameSlot)
	defer func() {
		h.multiCraft, h.autoCraft = nil, nil
		h.ignoreDestroy = false
		if err != nil {
			h.reject(req.RequestID, s, refusalStatus(err))
			return
		}
		clear(h.recordedResp)
		h.recordedResp = h.recordedResp[:0]
		mark := len(h.batch.Changes())
		h.batch.Commit()
		h.recordBatchChanges(mark)
		clear(h.recordedResp)
		h.recordedResp = h.recordedResp[:0]
		h.batch = nil
		h.resolve(req.RequestID, s)
	}()

	for _, action := range req.Actions {
		if h.multiCraft != nil {
			switch action.(type) {
			case *mc.ConsumeStackRequestAction, *mc.CraftResultsDeprecatedStackRequestAction:
			default:
				return fmt.Errorf("multi recipe contains unexpected action %T", action)
			}
		}
		if _, consume := action.(*mc.ConsumeStackRequestAction); h.autoCraft != nil && !consume {
			// The Consume actions of a recipe-book craft have all come:
			// what follows takes its results.
			if err = h.finishAutoCraft(); err != nil {
				err = fmt.Errorf("%T: %w", action, err)
				return
			}
		}
		var handled bool
		err, handled = h.handleAction(action, req, s, tx, c)
		if !handled {
			return fmt.Errorf("unhandled stack request action %#v", action)
		}
		if err != nil {
			err = fmt.Errorf("%T: %w", action, err)
			return
		}
	}
	if h.multiCraft != nil {
		return h.finishMultiCraft()
	}
	if h.autoCraft != nil {
		return h.finishAutoCraft()
	}
	return
}

// handleTake handles a Take stack request action.
func (h *ItemStackRequestHandler) handleTake(a *mc.TakeStackRequestAction, s *Session, tx *world.Tx) error {
	switch a.Source.Container.ContainerID {
	case mc.ContainerTradeResultPreview, mc.ContainerTradeTwoResultPreview:
		return h.handleMerchantTrade(a.Source, a.Destination, a.Count, s, tx)
	default:
		return h.handleTransfer(a.Source, a.Destination, a.Count, s, tx)
	}
}

// handleMerchantTrade takes the result of an offer of the merchant of the
// trade screen, which the client names by its index, to a slot.
func (h *ItemStackRequestHandler) handleMerchantTrade(from, to mc.StackRequestSlotInfo, count byte, s *Session, tx *world.Tx) error {
	dest, ok := s.ref(to, tx)
	if !ok {
		return fmt.Errorf("unknown trade result destination %v", to.Container.ContainerID)
	}
	// The client takes the result of an offer from the slot of its
	// index.
	mark := len(h.batch.Changes())
	err := h.batch.TakeTrade(int(from.Slot), int(count), dest)
	h.recordBatchChanges(mark)
	return tradeResult(err)
}

// tradeResult returns err, the error of an operation that put the result
// of a trade in a slot, with the status BDS 1.26.52.3 refuses the request
// with if the slot does not take it: 50, where it refuses an item another
// operation puts there with 55.
func tradeResult(err error) error {
	if errors.Is(err, menu.ErrSlotRefusesItem) {
		return refusal{status: mc.ItemStackResponseStatusFailedToValidateDstSlot, err: err}
	}
	return err
}

// handlePlace handles a Place stack request action.
func (h *ItemStackRequestHandler) handlePlace(a *mc.PlaceStackRequestAction, s *Session, tx *world.Tx) error {
	return h.handleTransfer(a.Source, a.Destination, a.Count, s, tx)
}

// handleTransfer handles the transferring of x count from a source slot to a destination slot.
func (h *ItemStackRequestHandler) handleTransfer(from, to mc.StackRequestSlotInfo, count byte, s *Session, tx *world.Tx) error {
	src, dst, err := s.refPair(from, to, tx)
	if err != nil {
		return err
	}
	if err := sameSlot(src, dst); err != nil {
		return err
	}
	if err := h.verifySlots(s, tx, from, to); err != nil {
		return fmt.Errorf("source slot out of sync: %w", err)
	}
	mark := len(h.batch.Changes())
	err = h.batch.Move(src, dst, int(count))
	h.recordBatchChanges(mark)
	if from.Container.ContainerID == mc.ContainerCreatedOutput && s.merchantTradeOpen() {
		return tradeResult(err)
	}
	return err
}

// handleSwap handles a Swap stack request action.
func (h *ItemStackRequestHandler) handleSwap(a *mc.SwapStackRequestAction, s *Session, tx *world.Tx) error {
	src, dst, err := s.refPair(a.Source, a.Destination, tx)
	if err != nil {
		return err
	}
	if err := sameSlot(src, dst); err != nil {
		return err
	}
	if err := h.verifySlots(s, tx, a.Source, a.Destination); err != nil {
		return fmt.Errorf("slot out of sync: %w", err)
	}
	// BDS 1.26.52.3 swaps two stacks only: it refuses a swap of an empty
	// source (49) or with an empty destination (50), as the client moves a
	// stack into an empty slot with a Place or a Take.
	if it, _ := h.batch.Item(src.Slot); it.Empty() {
		return refusal{status: mc.ItemStackResponseStatusFailedToValidateSrcSlot, err: fmt.Errorf("swap of the empty slot %d", src.Index)}
	}
	if it, _ := h.batch.Item(dst.Slot); it.Empty() {
		return refusal{status: mc.ItemStackResponseStatusFailedToValidateDstSlot, err: fmt.Errorf("swap with the empty slot %d", dst.Index)}
	}
	mark := len(h.batch.Changes())
	err = h.batch.Swap(src, dst)
	h.recordBatchChanges(mark)
	return err
}

// sameSlot refuses a source and a destination that are one slot, however
// the client names it: as the hot bar or the inventory, the off hand at
// any index. BDS 1.26.52.3 refuses them (48) before it checks the stack
// IDs that name them.
func sameSlot(src, dst menu.Ref) error {
	if src.Slot != dst.Slot {
		return nil
	}
	return refusal{
		status: mc.ItemStackResponseStatusDstContainerAndSlotEqualToSrcContainerAndSlot,
		err:    fmt.Errorf("slot %d is both the source and the destination: %w", src.Index, menu.ErrSameSlot),
	}
}

// refPair returns the slots of a source and a destination of an item stack
// request, as ref returns them.
func (s *Session) refPair(from, to mc.StackRequestSlotInfo, tx *world.Tx) (src, dst menu.Ref, err error) {
	src, ok := s.ref(from, tx)
	if !ok {
		return src, dst, fmt.Errorf("unknown source container %v", from.Container.ContainerID)
	}
	dst, ok = s.ref(to, tx)
	if !ok {
		return src, dst, fmt.Errorf("unknown destination container %v", to.Container.ContainerID)
	}
	return src, dst, nil
}

// handleDestroy handles the destroying of an item by moving it into the creative inventory.
func (h *ItemStackRequestHandler) handleDestroy(a *mc.DestroyStackRequestAction, s *Session, tx *world.Tx, c Controllable) error {
	if h.ignoreDestroy {
		return nil
	}
	if !c.GameMode().CreativeInventory() {
		return fmt.Errorf("can only destroy items in gamemode creative/spectator")
	}
	if err := h.verifySlot(a.Source, s, tx); err != nil {
		return fmt.Errorf("source slot out of sync: %w", err)
	}
	from, ok := s.ref(a.Source, tx)
	if !ok {
		return fmt.Errorf("unknown source container %v", a.Source.Container.ContainerID)
	}
	mark := len(h.batch.Changes())
	err := h.batch.Destroy(from, int(a.Count))
	h.recordBatchChanges(mark)
	return err
}

// handleDrop handles the dropping of an item by moving it outside the inventory while having the
// inventory opened.
func (h *ItemStackRequestHandler) handleDrop(a *mc.DropStackRequestAction, s *Session, tx *world.Tx) error {
	if err := h.verifySlot(a.Source, s, tx); err != nil {
		return fmt.Errorf("source slot out of sync: %w", err)
	}
	from, ok := s.ref(a.Source, tx)
	if !ok {
		return fmt.Errorf("unknown source container %v", a.Source.Container.ContainerID)
	}
	mark := len(h.batch.Changes())
	err := h.batch.Drop(from, int(a.Count))
	h.recordBatchChanges(mark)
	return err
}

// handleMineBlock handles the action associated with a block being mined by the player. This seems to be a workaround
// by Mojang to deal with the durability changes client-side.
func (h *ItemStackRequestHandler) handleMineBlock(a *mc.MineBlockStackRequestAction, s *Session, tx *world.Tx) error {
	if a.HotbarSlot < 0 || a.HotbarSlot > 8 {
		return fmt.Errorf("mine block hotbar slot %d exceeds range 0-8", a.HotbarSlot)
	}
	slot := mc.StackRequestSlotInfo{
		Container:      mc.FullContainerName{ContainerID: mc.ContainerInventory},
		Slot:           byte(a.HotbarSlot),
		StackNetworkID: a.StackNetworkID,
	}
	if err := h.verifySlot(slot, s, tx); err != nil {
		return err
	}
	r, ok := s.ref(slot, tx)
	if !ok {
		return fmt.Errorf("unknown container %v", slot.Container.ContainerID)
	}
	mark := len(h.batch.Changes())
	err := h.batch.Touch(r)
	h.recordBatchChanges(mark)
	return err
}

// handleCraft handles the CraftRecipe request action.
func (h *ItemStackRequestHandler) handleCraft(a *mc.CraftRecipeStackRequestAction, s *Session) error {
	craft, ok := s.recipes[a.RecipeNetworkID]
	if !ok {
		// Try dynamic recipes if no static recipe matches
		return h.craftDynamic(int(a.NumberOfCrafts))
	}
	if multi, ok := craft.(recipe.Multi); ok {
		started, err := h.batch.BeginMultiCraft(multi, int(a.NumberOfCrafts))
		if err != nil {
			return err
		}
		h.multiCraft = &multiCraft{batch: started, times: int(a.NumberOfCrafts), consumed: make(map[byte]int)}
		return nil
	}
	mark := len(h.batch.Changes())
	err := h.batch.Craft(craft, int(a.NumberOfCrafts))
	h.recordBatchChanges(mark)
	if err != nil {
		return fmt.Errorf("recipe with network id %v: %w", a.RecipeNetworkID, err)
	}
	return nil
}

// craftDynamic crafts the dynamic recipe that the crafting grid matches.
func (h *ItemStackRequestHandler) craftDynamic(timesCrafted int) error {
	mark := len(h.batch.Changes())
	err := h.batch.CraftDynamic(timesCrafted)
	h.recordBatchChanges(mark)
	return err
}

// handleMultiConsume consumes a slot of the input of the special recipe
// being crafted.
func (h *ItemStackRequestHandler) handleMultiConsume(a *mc.ConsumeStackRequestAction, s *Session, tx *world.Tx) error {
	batch := h.multiCraft.batch
	inputs := batch.Inputs()
	if len(inputs) == 0 {
		return fmt.Errorf("multi recipe has no crafting inputs")
	}
	inputSlot := int(a.Source.Slot) - inputs[0].Index
	if inputSlot < 0 || inputSlot >= len(inputs) {
		return fmt.Errorf("multi recipe consumed slot outside the crafting grid")
	}
	if container, _ := nameParts(inputs[inputSlot].Name); a.Source.Container.ContainerID != container || a.Count == 0 {
		return fmt.Errorf("multi recipe consumed invalid crafting input")
	}
	if _, ok := h.multiCraft.consumed[a.Source.Slot]; ok {
		return fmt.Errorf("multi recipe consumed crafting slot %v more than once", a.Source.Slot)
	}
	if err := h.verifySlot(a.Source, s, tx); err != nil {
		return err
	}
	if err := batch.Consume(inputs[inputSlot], int(a.Count)); err != nil {
		return err
	}
	h.multiCraft.consumed[a.Source.Slot] = int(a.Count)
	return nil
}

// handleMultiResult keeps the result the client names for the special
// recipe being crafted.
func (h *ItemStackRequestHandler) handleMultiResult(a *mc.CraftResultsDeprecatedStackRequestAction) error {
	craft := h.multiCraft
	if craft.result != nil || int(a.TimesCrafted) != craft.times || len(a.ResultItems) != 1 {
		return fmt.Errorf("multi recipe supplied invalid result metadata")
	}
	result := a.ResultItems[0]
	if result.Count == 0 {
		return fmt.Errorf("multi recipe result count must be at least 1")
	}
	craft.result = &result
	return nil
}

// finishMultiCraft finishes the special recipe being crafted, whose result
// must be the one the client named.
func (h *ItemStackRequestHandler) finishMultiCraft() error {
	craft := h.multiCraft
	if craft.result == nil {
		return fmt.Errorf("multi recipe requires one result and all consumed inputs")
	}
	requested := *craft.result
	mark := len(h.batch.Changes())
	err := craft.batch.Finish(func(result item.Stack) bool { return requestedMultiResultMatches(result, requested) })
	h.recordBatchChanges(mark)
	return err
}

// requestedMultiResultMatches reports whether the result a client names for
// a special recipe is the stack the recipe makes.
func requestedMultiResultMatches(want item.Stack, got mc.StackRequestItem) bool {
	name, meta := want.Item().EncodeItem()
	if got.Identifier != name || got.MetadataValue > math.MaxInt16 || int16(got.MetadataValue) != meta || int(got.Count) != want.Count() {
		return false
	}
	wantNBT := networkItemNBT(want)
	return len(wantNBT) == 0 && len(got.NBTData) == 0 || reflect.DeepEqual(wantNBT, got.NBTData)
}

// handleAutoCraft handles the AutoCraftRecipe request action.
func (h *ItemStackRequestHandler) handleAutoCraft(a *mc.AutoCraftRecipeStackRequestAction, s *Session) error {
	craft, ok := s.recipes[a.RecipeNetworkID]
	if !ok {
		// Try dynamic recipes if no static recipe matches
		return h.craftDynamic(int(a.NumberOfCrafts))
	}
	ac, err := h.batch.BeginAutoCraft(craft, int(a.NumberOfCrafts))
	if err != nil {
		return fmt.Errorf("recipe with network id %v: %w", a.RecipeNetworkID, err)
	}
	// BDS refuses a recipe-book craft unless the inventory or a
	// crafting table is open, with a crafter open too.
	if s.menu.Load() != nil {
		if s.openedContainerID.Load() != uint32(mc.ContainerTypeWorkbench) {
			return fmt.Errorf("recipe with network id %v crafted outside a crafting screen", a.RecipeNetworkID)
		}
	} else if !s.windows.inventory {
		return fmt.Errorf("recipe with network id %v crafted outside a crafting screen", a.RecipeNetworkID)
	}
	h.autoCraft = &autoCraft{batch: ac, id: a.RecipeNetworkID, consumed: make(map[mc.StackRequestSlotInfo]bool)}
	return nil
}

// handleAutoCraftConsume pays for the recipe-book craft in progress with
// the slot a Consume action names.
func (h *ItemStackRequestHandler) handleAutoCraftConsume(a *mc.ConsumeStackRequestAction, s *Session, tx *world.Tx) error {
	craft := h.autoCraft
	switch a.Source.Container.ContainerID {
	case mc.ContainerCombinedHotBarAndInventory:
	case mc.ContainerCraftingInput:
		if !craft.batch.InGrid(menu.Slot{Inv: s.ui, Index: int(a.Source.Slot)}) {
			return fmt.Errorf("recipe %v: consumed slot %v outside the crafting grid", craft.id, a.Source.Slot)
		}
	default:
		return fmt.Errorf("recipe %v: cannot consume from container %v", craft.id, a.Source.Container.ContainerID)
	}
	key := mc.StackRequestSlotInfo{Container: a.Source.Container, Slot: a.Source.Slot}
	if craft.consumed[key] {
		return fmt.Errorf("recipe %v: consumed slot %v of container %v more than once", craft.id, a.Source.Slot, a.Source.Container.ContainerID)
	}
	craft.consumed[key] = true
	if err := h.verifySlot(a.Source, s, tx); err != nil {
		return err
	}
	r, ok := s.ref(a.Source, tx)
	if !ok {
		return fmt.Errorf("unknown container %v", a.Source.Container.ContainerID)
	}
	mark := len(h.batch.Changes())
	err := craft.batch.Pay(r, int(a.Count))
	h.recordBatchChanges(mark)
	if err != nil {
		return fmt.Errorf("recipe %v: %w", craft.id, err)
	}
	return nil
}

// finishAutoCraft creates the results of the recipe-book craft in progress
// once the client has named all the slots that pay for it.
func (h *ItemStackRequestHandler) finishAutoCraft() error {
	craft := h.autoCraft
	h.autoCraft = nil
	mark := len(h.batch.Changes())
	err := craft.batch.Finish()
	h.recordBatchChanges(mark)
	if err != nil {
		return fmt.Errorf("recipe %v: %w", craft.id, err)
	}
	return nil
}

// handleCreativeCraft handles the CreativeCraft request action.
func (h *ItemStackRequestHandler) handleCreativeCraft(a *mc.CraftCreativeStackRequestAction, c Controllable) error {
	if !c.GameMode().CreativeInventory() {
		return fmt.Errorf("can only craft creative items in gamemode creative/spectator")
	}
	if a.CreativeItemNetworkID == 0 {
		return fmt.Errorf("creative item network ID must be at least 1")
	}
	mark := len(h.batch.Changes())
	err := h.batch.CreateCreative(int(a.CreativeItemNetworkID - 1))
	h.recordBatchChanges(mark)
	return err
}

// handleCraftRecipeOptional handles the CraftRecipeOptional request action, sent when taking a result from an anvil
// menu. It also contains information such as the new name of the item and the multi-recipe network ID.
func (h *ItemStackRequestHandler) handleCraftRecipeOptional(a *mc.CraftRecipeOptionalStackRequestAction, filterStrings []string) error {
	var name *string
	if len(filterStrings) > 0 {
		// Guard against client-provided indexes that would otherwise panic when slicing.
		index := int64(a.FilterStringIndex)
		if index < 0 || index >= int64(len(filterStrings)) {
			return fmt.Errorf("filter string index %v is out of bounds", a.FilterStringIndex)
		}
		name = &filterStrings[index]
	}
	mark := len(h.batch.Changes())
	err := h.batch.Repair(name)
	h.recordBatchChanges(mark)
	return err
}

// handleSmithing handles a CraftRecipe stack request action made using a smithing table.
func (h *ItemStackRequestHandler) handleSmithing(a *mc.CraftRecipeStackRequestAction, s *Session) error {
	craft, ok := s.recipes[a.RecipeNetworkID]
	if !ok {
		return fmt.Errorf("recipe with network id %v does not exist", a.RecipeNetworkID)
	}
	mark := len(h.batch.Changes())
	err := h.batch.Smith(craft)
	h.recordBatchChanges(mark)
	return err
}

// handleStonecutting handles a CraftRecipe stack request action made using a stonecutter.
func (h *ItemStackRequestHandler) handleStonecutting(a *mc.CraftRecipeStackRequestAction, s *Session) error {
	craft, ok := s.recipes[a.RecipeNetworkID]
	if !ok {
		return fmt.Errorf("recipe with network id %v does not exist", a.RecipeNetworkID)
	}
	mark := len(h.batch.Changes())
	err := h.batch.Cut(craft, int(a.NumberOfCrafts))
	h.recordBatchChanges(mark)
	return err
}

// handleLoomCraft handles a CraftLoomRecipe stack request action made using a loom table.
func (h *ItemStackRequestHandler) handleLoomCraft(a *mc.CraftLoomRecipeStackRequestAction) error {
	pattern, ok := block.BannerPatternByID(a.Pattern)
	if !ok {
		return fmt.Errorf("unknown banner pattern id %q", a.Pattern)
	}
	mark := len(h.batch.Changes())
	err := h.batch.Weave(pattern, int(a.TimesCrafted))
	h.recordBatchChanges(mark)
	return err
}

// handleBeaconPayment handles the selection of effects in a beacon and the removal of the item used to pay
// for those effects.
func (h *ItemStackRequestHandler) handleBeaconPayment(a *mc.BeaconPaymentStackRequestAction) error {
	primary, err := beaconEffect(a.PrimaryEffect)
	if err != nil {
		return fmt.Errorf("primary effect selected is not allowed: %w", err)
	}
	secondary, err := beaconEffect(a.SecondaryEffect)
	if err != nil {
		return fmt.Errorf("secondary effect selected is not allowed: %w", err)
	}
	mark := len(h.batch.Changes())
	err = h.batch.PayBeacon(primary, secondary)
	h.recordBatchChanges(mark)
	if err != nil {
		return err
	}
	// The client will send a Destroy action after this action, which
	// is ignored: the payment is gone already.
	h.ignoreDestroy = true
	return nil
}

// beaconEffect returns the lasting effect of the ID of a beacon payment, nil
// for 0, no effect. An ID of no effect, or of an instant one, fails.
func beaconEffect(id int32) (effect.LastingType, error) {
	if id == 0 {
		return nil, nil
	}
	e, ok := effect.ByID(int(id))
	if !ok {
		return nil, fmt.Errorf("unknown effect %v", id)
	}
	lasting, ok := e.(effect.LastingType)
	if !ok {
		return nil, fmt.Errorf("effect %v is not lasting", id)
	}
	return lasting, nil
}

// merchantTradeOpen reports if the session has a trade screen open.
func (s *Session) merchantTradeOpen() bool {
	m := s.menu.Load()
	return m != nil && m.Kind() == menu.Merchant
}

// handleMerchantCraft handles the trade request the Bedrock trade screen
// sends: a CraftRecipe action naming the offer by its network ID, which is
// its index plus one, followed by Consume actions for the inputs the player
// put in the two input slots and the taking of the created output.
func (h *ItemStackRequestHandler) handleMerchantCraft(a *mc.CraftRecipeStackRequestAction) error {
	// The client names the offer by its network ID, its index plus one.
	index, times := int(a.RecipeNetworkID)-1, max(int(a.NumberOfCrafts), 1)
	mark := len(h.batch.Changes())
	err := h.batch.Trade(index, times)
	h.recordBatchChanges(mark)
	return err
}

// verifySlots verifies a list of slots passed.
func (h *ItemStackRequestHandler) verifySlots(s *Session, tx *world.Tx, slots ...mc.StackRequestSlotInfo) error {
	for _, slot := range slots {
		if err := h.verifySlot(slot, s, tx); err != nil {
			return err
		}
	}
	return nil
}

// verifySlot checks if the slot passed by the client is the same as that expected by the server.
func (h *ItemStackRequestHandler) verifySlot(slot mc.StackRequestSlotInfo, s *Session, tx *world.Tx) error {
	if err := h.tryAcknowledgeChanges(s, tx, slot); err != nil {
		return err
	}
	if len(h.responseChanges) > maxResponseChanges {
		return fmt.Errorf("too many unacknowledged request slot changes")
	}
	inv, ok := s.invByID(int32(slot.Container.ContainerID), tx)
	if !ok {
		return fmt.Errorf("unknown container %v", slot.Container.ContainerID)
	}

	i, err := h.itemInSlot(slot, s, tx)
	if err != nil {
		return err
	}
	clientID, err := h.resolveID(inv, slot)
	if err != nil {
		return err
	}
	// The client seems to send negative stack network IDs for predictions, which we can ignore. We'll simply
	// override this network ID later.
	// item.Stack keeps its network stack ID unexported; session.item_id reads it via go:linkname.
	if id := item_id(i); id != clientID {
		return fmt.Errorf("stack ID mismatch: client expected %v, but server had %v", clientID, id)
	}
	return nil
}

// resolveID resolves the stack network ID in the slot passed. If it is negative, it points to an earlier
// request, in which case it will look it up in the changes of an earlier response to a request to find the
// actual stack network ID in the slot. If it is positive, the ID will be returned again.
func (h *ItemStackRequestHandler) resolveID(inv *inventory.Inventory, slot mc.StackRequestSlotInfo) (int32, error) {
	if slot.StackNetworkID >= 0 {
		return slot.StackNetworkID, nil
	}
	containerChanges, ok := h.responseChanges[slot.StackNetworkID]
	if !ok {
		return 0, fmt.Errorf("slot pointed to stack request %v, but request could not be found", slot.StackNetworkID)
	}
	changes, ok := containerChanges[inv]
	if !ok {
		return 0, fmt.Errorf("slot pointed to stack request %v with container %v, but that container was not changed in the request", slot.StackNetworkID, slot.Container.ContainerID)
	}
	actual, ok := changes[slot.Slot]
	if !ok {
		return 0, fmt.Errorf("slot pointed to stack request %v with container %v and slot %v, but that slot was not changed in the request", slot.StackNetworkID, slot.Container.ContainerID, slot.Slot)
	}
	if h.current.Sub(actual.timestamp) > time.Second*5 {
		h.removeResponseSlot(slot.StackNetworkID, inv, slot.Slot)
		return 0, fmt.Errorf("slot pointed to expired stack request %v", slot.StackNetworkID)
	}
	return actual.id, nil
}

var (
	respInvMapPool = sync.Pool{
		New: func() any { return make(map[*inventory.Inventory]map[byte]responseChange, 2) },
	}
	respSlotMapPool = sync.Pool{
		New: func() any { return make(map[byte]responseChange, 4) },
	}
)

type packedStackResponseSmall struct {
	pk    mc.ItemStackResponsePacket
	resps [1]mc.ItemStackResponse
	info  [2]mc.StackResponseContainerInfo
	slots [4]mc.StackResponseSlotInfo
}

type packedStackReject struct {
	pk    mc.ItemStackResponsePacket
	resps [1]mc.ItemStackResponse
}

// tryAcknowledgeChanges acknowledges any cached response changes for the slot
// named by a non-negative client stack network ID in O(1) via pendingSlotReqs.
func (h *ItemStackRequestHandler) tryAcknowledgeChanges(s *Session, tx *world.Tx, slot mc.StackRequestSlotInfo) error {
	inv, ok := s.invByID(int32(slot.Container.ContainerID), tx)
	if !ok {
		return fmt.Errorf("could not find container with id %v", slot.Container.ContainerID)
	}
	if slot.StackNetworkID < 0 || len(h.pendingSlotReqs) == 0 {
		return nil
	}
	key := invSlotKey{inv: inv, slot: slot.Slot}
	reqs, ok := h.pendingSlotReqs[key]
	if !ok {
		return nil
	}
	delete(h.pendingSlotReqs, key)
	for requestID := range reqs {
		h.deleteResponseEntry(requestID, inv, slot.Slot)
	}
	return nil
}

func (h *ItemStackRequestHandler) trackPendingSlot(reqID int32, inv *inventory.Inventory, slot byte) {
	if h.pendingSlotReqs == nil {
		h.pendingSlotReqs = make(map[invSlotKey]map[int32]struct{})
	}
	key := invSlotKey{inv: inv, slot: slot}
	reqs := h.pendingSlotReqs[key]
	if reqs == nil {
		reqs = make(map[int32]struct{}, 1)
		h.pendingSlotReqs[key] = reqs
	}
	reqs[reqID] = struct{}{}
}

func (h *ItemStackRequestHandler) untrackPendingSlot(reqID int32, inv *inventory.Inventory, slot byte) {
	key := invSlotKey{inv: inv, slot: slot}
	reqs := h.pendingSlotReqs[key]
	if reqs == nil {
		return
	}
	delete(reqs, reqID)
	if len(reqs) == 0 {
		delete(h.pendingSlotReqs, key)
	}
}

func (h *ItemStackRequestHandler) deleteResponseEntry(reqID int32, inv *inventory.Inventory, slot byte) {
	byInv := h.responseChanges[reqID]
	if byInv == nil {
		return
	}
	if bySlot := byInv[inv]; bySlot != nil {
		delete(bySlot, slot)
		if len(bySlot) == 0 {
			delete(byInv, inv)
			respSlotMapPool.Put(bySlot)
		}
	}
	if len(byInv) == 0 {
		delete(h.responseChanges, reqID)
		respInvMapPool.Put(byInv)
	}
}

func (h *ItemStackRequestHandler) removeResponseSlot(reqID int32, inv *inventory.Inventory, slot byte) {
	h.deleteResponseEntry(reqID, inv, slot)
	h.untrackPendingSlot(reqID, inv, slot)
}

func (h *ItemStackRequestHandler) maybePruneResponseChanges() {
	if len(h.responseChanges) == 0 {
		return
	}
	if !h.lastPrune.IsZero() && h.current.Sub(h.lastPrune) < time.Second {
		return
	}
	h.pruneResponseChanges(0)
}

// itemInSlot looks for the item in the slot as indicated by the slot info passed.
func (h *ItemStackRequestHandler) itemInSlot(slot mc.StackRequestSlotInfo, s *Session, tx *world.Tx) (item.Stack, error) {
	ref, ok := s.ref(slot, tx)
	if !ok {
		return item.Stack{}, fmt.Errorf("unable to find container with ID %v slot %v", slot.Container.ContainerID, slot.Slot)
	}
	return ref.Slot.Inv.Item(ref.Slot.Index)
}

// recordChange records that the slot of the container ID passed, of the
// inventory inv, was set to i: the response to the request shows it, and a
// later request may name the stack by the ID of this one.
func (h *ItemStackRequestHandler) recordChange(container, slot byte, inv *inventory.Inventory, i item.Stack) {
	respSlot := mc.StackResponseSlotInfo{
		Slot:                 slot,
		HotbarSlot:           slot,
		Count:                byte(i.Count()),
		StackNetworkID:       item_id(i),
		DurabilityCorrection: int32(i.MaxDurability() - i.Durability()),
	}

	if h.changes == nil {
		h.changes = map[byte]map[byte]changeInfo{}
	}
	slotMap := h.changes[container]
	if slotMap == nil {
		slotMap = map[byte]changeInfo{}
		h.changes[container] = slotMap
	}
	slotMap[slot] = changeInfo{after: respSlot}

	if h.currentRequest >= 0 {
		return
	}
	if h.responseChanges == nil {
		h.responseChanges = map[int32]map[*inventory.Inventory]map[byte]responseChange{}
	}
	byInv := h.responseChanges[h.currentRequest]
	if byInv == nil {
		if len(h.responseChanges) >= maxResponseChanges {
			h.pruneResponseChanges(h.currentRequest)
			if len(h.responseChanges) >= maxResponseChanges {
				return
			}
		}
		byInv = respInvMapPool.Get().(map[*inventory.Inventory]map[byte]responseChange)
		h.responseChanges[h.currentRequest] = byInv
	}
	bySlot := byInv[inv]
	if bySlot == nil {
		bySlot = respSlotMapPool.Get().(map[byte]responseChange)
		byInv[inv] = bySlot
	}
	prev, hadPrev := bySlot[slot]
	h.recordedResp = append(h.recordedResp, respUndo{
		reqID:   h.currentRequest,
		inv:     inv,
		slot:    slot,
		hadPrev: hadPrev,
		prev:    prev,
	})
	bySlot[slot] = responseChange{
		id:        respSlot.StackNetworkID,
		timestamp: h.current,
	}
	h.trackPendingSlot(h.currentRequest, inv, slot)
}

func (h *ItemStackRequestHandler) pruneResponseChanges(excludeReq int32) {
	h.lastPrune = h.current
	for requestID, containerChanges := range h.responseChanges {
		if excludeReq != 0 && requestID == excludeReq {
			continue
		}
		for newInv, changes := range containerChanges {
			for slotIndex, val := range changes {
				if h.current.Sub(val.timestamp) > time.Second*5 {
					delete(changes, slotIndex)
					h.untrackPendingSlot(requestID, newInv, slotIndex)
				}
			}
			if len(changes) == 0 {
				delete(containerChanges, newInv)
				respSlotMapPool.Put(changes)
			}
		}
		if len(containerChanges) == 0 {
			delete(h.responseChanges, requestID)
			respInvMapPool.Put(containerChanges)
		}
	}
}

// recordBatchChanges records any changes appended to h.batch.Changes() starting at index from.
func (h *ItemStackRequestHandler) recordBatchChanges(from int) {
	for _, c := range h.batch.Changes()[from:] {
		container, slot := nameParts(c.Ref.Name)
		h.recordChange(container, slot, c.Ref.Inv, c.After)
	}
}

// resolve resolves the request with the ID passed.
func (h *ItemStackRequestHandler) resolve(id int32, s *Session) {
	nonEmpty, totalSlots := 0, 0
	for _, slotInfo := range h.changes {
		if n := len(slotInfo); n > 0 {
			nonEmpty++
			totalSlots += n
		}
	}
	switch {
	case nonEmpty == 0:
		p := &packedStackReject{
			resps: [1]mc.ItemStackResponse{{Status: mc.ItemStackResponseStatusOK, RequestID: id}},
		}
		p.pk.Responses = p.resps[:]
		s.writePacket(&p.pk)
	case nonEmpty <= 2 && totalSlots <= 4:
		p := &packedStackResponseSmall{}
		slotOff, ci := 0, 0
		for container, slotInfo := range h.changes {
			if len(slotInfo) == 0 {
				continue
			}
			start := slotOff
			for _, slot := range slotInfo {
				p.slots[slotOff] = slot.after
				slotOff++
			}
			clear(slotInfo)
			p.info[ci] = mc.StackResponseContainerInfo{
				Container: mc.FullContainerName{ContainerID: container},
				SlotInfo:  p.slots[start:slotOff:slotOff],
			}
			ci++
		}
		p.resps[0] = mc.ItemStackResponse{
			Status:        mc.ItemStackResponseStatusOK,
			RequestID:     id,
			ContainerInfo: p.info[:ci:ci],
		}
		p.pk.Responses = p.resps[:]
		s.writePacket(&p.pk)
	default:
		info := make([]mc.StackResponseContainerInfo, 0, nonEmpty)
		flat := make([]mc.StackResponseSlotInfo, 0, totalSlots)
		for container, slotInfo := range h.changes {
			if len(slotInfo) == 0 {
				continue
			}
			start := len(flat)
			for _, slot := range slotInfo {
				flat = append(flat, slot.after)
			}
			clear(slotInfo)
			info = append(info, mc.StackResponseContainerInfo{
				Container: mc.FullContainerName{ContainerID: container},
				SlotInfo:  flat[start:len(flat):len(flat)],
			})
		}
		s.writePacket(&mc.ItemStackResponsePacket{Responses: []mc.ItemStackResponse{{
			Status:        mc.ItemStackResponseStatusOK,
			RequestID:     id,
			ContainerInfo: info,
		}}})
	}
}

// refusal is an error that refuses a request with a status of its own: the
// one BDS 1.26.52.3 refuses the request with.
type refusal struct {
	status uint8
	err    error
}

func (r refusal) Error() string { return r.err.Error() }
func (r refusal) Unwrap() error { return r.err }

// refusalStatus returns the status of the response that refuses a request
// for err: that of the refusal it wraps, BDS's for the reasons of the menu
// it names, or else the generic error.
func refusalStatus(err error) uint8 {
	var r refusal
	var missing menu.MissingInputError
	switch {
	case errors.As(err, &r):
		return r.status
	case errors.As(err, &missing) && missing.Role == menu.RoleSmithingTemplate:
		// The input and the material are there: BDS finds no recipe of
		// what the table holds.
		return mc.ItemStackResponseStatusMismatchedRecipeForInputGridItems
	case errors.As(err, &missing):
		return mc.ItemStackResponseStatusMissingInputItem
	case errors.Is(err, menu.ErrSameSlot):
		return mc.ItemStackResponseStatusDstContainerAndSlotEqualToSrcContainerAndSlot
	case errors.Is(err, menu.ErrSlotRefusesItem):
		return mc.ItemStackResponseStatusCannotPlaceItem
	}
	return mc.ItemStackResponseStatusError
}

// reject rejects the item stack request sent by the client so that it is
// reverted client-side, with the status passed.
func (h *ItemStackRequestHandler) reject(id int32, s *Session, status uint8) {
	p := &packedStackReject{
		resps: [1]mc.ItemStackResponse{{Status: status, RequestID: id}},
	}
	p.pk.Responses = p.resps[:]
	s.writePacket(&p.pk)

	// Undo the changes made for the actions that were valid, the last first, so that a slot changed more than
	// once ends up with what it held before the request.
	h.batch.Rollback()
	h.batch = nil
	for i := len(h.recordedResp) - 1; i >= 0; i-- {
		u := h.recordedResp[i]
		if !u.hadPrev {
			h.removeResponseSlot(u.reqID, u.inv, u.slot)
			continue
		}
		if h.responseChanges == nil || h.current.Sub(u.prev.timestamp) > time.Second*5 {
			h.untrackPendingSlot(u.reqID, u.inv, u.slot)
			continue
		}
		byInv := h.responseChanges[u.reqID]
		if byInv == nil {
			if len(h.responseChanges) >= maxResponseChanges {
				h.untrackPendingSlot(u.reqID, u.inv, u.slot)
				continue
			}
			byInv = respInvMapPool.Get().(map[*inventory.Inventory]map[byte]responseChange)
			h.responseChanges[u.reqID] = byInv
		}
		bySlot := byInv[u.inv]
		if bySlot == nil {
			bySlot = respSlotMapPool.Get().(map[byte]responseChange)
			byInv[u.inv] = bySlot
		}
		bySlot[u.slot] = u.prev
		h.trackPendingSlot(u.reqID, u.inv, u.slot)
	}
	clear(h.recordedResp)
	h.recordedResp = h.recordedResp[:0]
	for _, m := range h.changes {
		clear(m)
	}
}
