package session

import (
	"time"

	"github.com/dm-vev/adamant/server/block/cube"
	"github.com/dm-vev/adamant/server/client"
	"github.com/dm-vev/adamant/server/entity"
	"github.com/dm-vev/adamant/server/entity/effect"
	"github.com/dm-vev/adamant/server/item"
	"github.com/dm-vev/adamant/server/menu"
	"github.com/dm-vev/adamant/server/player/bossbar"
	"github.com/dm-vev/adamant/server/player/debug"
	"github.com/dm-vev/adamant/server/player/dialogue"
	"github.com/dm-vev/adamant/server/player/form"
	"github.com/dm-vev/adamant/server/player/hud"
	"github.com/dm-vev/adamant/server/player/input"
	"github.com/dm-vev/adamant/server/player/scoreboard"
	"github.com/dm-vev/adamant/server/player/skin"
	"github.com/dm-vev/adamant/server/text"
	"github.com/dm-vev/adamant/server/world"
	"github.com/go-gl/mathgl/mgl64"
	"github.com/google/uuid"
)

// Stubs owned by java-gameplay; remove this file once gameplay files replace every symbol.

func (s *Session) handleRawPacket(int32, []byte, *world.Tx, Controllable) error { return nil }
func (s *Session) tickGameplay(*world.Tx, Controllable) error                    { return nil }

func (s *Session) ClientMoving() bool                  { return s.moving.Load() }
func (s *Session) HandlingInput() bool                 { return s.handlingInput.Load() }
func (s *Session) ViewerEntity() *world.EntityHandle   { return s.ent }
func (s *Session) ListPlayer(client.Listed)            {}
func (s *Session) UnlistPlayer(client.Listed)          {}
func (s *Session) Bind(*world.EntityHandle, skin.Skin) {}
func (s *Session) Spawn(Controllable, *world.Tx)     {}
func (s *Session) Close(*world.Tx)                     {}

func (s *Session) ViewEntity(world.Entity)                                                 {}
func (s *Session) HideEntity(world.Entity)                                                 {}
func (s *Session) ViewEntityGameMode(world.Entity)                                         {}
func (s *Session) ViewEntityMovement(world.Entity, mgl64.Vec3, cube.Rotation, bool)        {}
func (s *Session) ViewEntityDisplacement(world.Entity, mgl64.Vec3, cube.Rotation, bool)    {}
func (s *Session) ViewEntityVelocity(world.Entity, mgl64.Vec3)                             {}
func (s *Session) ViewEntityMove(world.Entity, *world.EntityMove)                          {}
func (s *Session) ViewEntityTeleport(world.Entity, mgl64.Vec3)                             {}
func (s *Session) ViewEntityItems(world.Entity)                                            {}
func (s *Session) ViewEntityArmour(world.Entity)                                           {}
func (s *Session) ViewEntityAction(world.Entity, world.EntityAction)                       {}
func (s *Session) ViewEntityState(world.Entity)                                            {}
func (s *Session) ViewEntityAnimation(world.Entity, world.EntityAnimation)                 {}
func (s *Session) ViewEmote(world.Entity, uuid.UUID)                                       {}
func (s *Session) ViewSkin(world.Entity)                                                   {}
func (s *Session) ViewEntityWake(world.Entity)                                             {}
func (s *Session) StartShowingEntity(world.Entity)                                         {}
func (s *Session) StopShowingEntity(world.Entity)                                          {}
func (s *Session) ViewLayer() *world.ViewLayer                                             { return s.viewLayer }
func (s *Session) ViewLayerEntityChanged(world.Entity)                                     {}
func (s *Session) ViewNameTag(world.Entity, text.Text)                                     {}
func (s *Session) ViewPublicNameTag(world.Entity)                                          {}
func (s *Session) ViewAlwaysShowNameTag(world.Entity, bool)                                {}
func (s *Session) ViewPublicAlwaysShowNameTag(world.Entity)                                {}
func (s *Session) ViewScoreTag(world.Entity, text.Text)                                    {}
func (s *Session) ViewPublicScoreTag(world.Entity)                                         {}
func (s *Session) ViewVisibility(world.Entity, world.VisibilityLevel)                      {}
func (s *Session) RemoveViewLayer(world.Entity)                                            {}
func (s *Session) ViewInventories(*world.Tx, Controllable, menu.Inventories, *uint32) client.InventoryViews {
	return client.InventoryViews{}
}
func (s *Session) ViewMapData(world.MapData) error                                                 { return nil }
func (s *Session) ViewBrewingUpdate(time.Duration, time.Duration, int32, int32, int32, int32)      {}
func (s *Session) ViewFurnaceUpdate(time.Duration, time.Duration, time.Duration, time.Duration, time.Duration, time.Duration) {
}

func (s *Session) SendMessage(text.Text)                                         {}
func (s *Session) SendTip(text.Text)                                             {}
func (s *Session) SendPopup(text.Text)                                           {}
func (s *Session) SendJukeboxPopup(text.Text)                                    {}
func (s *Session) SendToast(text.Text, text.Text)                                {}
func (s *Session) SetTitleDurations(time.Duration, time.Duration, time.Duration) {}
func (s *Session) SendTitle(text.Text)                                           {}
func (s *Session) SendSubtitle(text.Text)                                        {}
func (s *Session) SendActionBarMessage(text.Text)                                {}
func (s *Session) SendBossBarID(string, text.Text, bossbar.Colour, float64)      {}
func (s *Session) RemoveBossBar()                                                {}
func (s *Session) RemoveBossBarID(string)                                        {}
func (s *Session) SendScoreboard(*scoreboard.Scoreboard)                         {}
func (s *Session) RemoveScoreboard()                                             {}
func (s *Session) SendCommandOutput(client.CommandOutput)                        {}
func (s *Session) SendForm(form.Form)                                            {}
func (s *Session) CloseForm()                                                    {}
func (s *Session) SendDialogue(dialogue.Dialogue, world.Entity)                  {}
func (s *Session) CloseDialogue()                                                {}
func (s *Session) OpenMenu(*menu.Menu, *world.Tx)                                {}
func (s *Session) CloseMenu(*menu.Menu, bool)                                    {}
func (s *Session) ViewTrades(*menu.Menu, entity.Merchant, []entity.MerchantOffer) {}
func (s *Session) ViewEnchantmentOptions([3]menu.EnchantmentOption)               {}
func (s *Session) ViewSlotChange(int, item.Stack)                                {}
func (s *Session) ViewCrafterSlotState(int, bool)                                {}
func (s *Session) ViewCrafterTriggered(bool)                                     {}
func (s *Session) OpenSign(cube.Pos, bool)                                       {}
func (s *Session) ShowHudElement(hud.Element)                                    {}
func (s *Session) HideHudElement(hud.Element)                                    {}
func (s *Session) HudElementHidden(hud.Element) bool                             { return false }
func (s *Session) SendHudUpdates()                                               {}
func (s *Session) AddDebugShape(debug.Shape)                                     {}
func (s *Session) RemoveDebugShape(debug.Shape)                                  {}
func (s *Session) VisibleDebugShapes() []debug.Shape                             { return nil }
func (s *Session) RemoveAllDebugShapes()                                         {}
func (s *Session) SendDebugShapes(world.Dimension)                               {}
func (s *Session) LockInput(input.Lock)                                          {}
func (s *Session) UnlockInput(input.Lock)                                        {}
func (s *Session) ClearInputLocks()                                              {}
func (s *Session) InputLocked(input.Lock) bool                                   { return false }
func (s *Session) SendInputLocks()                                               {}
func (s *Session) EnableCoordinates(bool)                                        {}
func (s *Session) EnableInstantRespawn(bool)                                     {}
func (s *Session) SendHealth(float64, float64, float64)                          {}
func (s *Session) SendFood(int, float64, float64)                                {}
func (s *Session) SendExperience(int, float64)                                   {}
func (s *Session) SendEffect(effect.Effect)                                      {}
func (s *Session) SendEffectModification(effect.Effect)                          {}
func (s *Session) SendEffectRemoval(effect.Type)                                 {}
func (s *Session) SendSpeed(float64)                                             {}
func (s *Session) SendAbilities(Controllable)                                    {}
func (s *Session) SendGameMode(Controllable)                                     {}
func (s *Session) SendPermissions(Controllable)                                  {}
func (s *Session) SendHeldSlot(int, Controllable, bool)                          {}
func (s *Session) SendRespawn(mgl64.Vec3, Controllable)                          {}
func (s *Session) SendPlayerSpawn(mgl64.Vec3)                                    {}
func (s *Session) SetPlayerSpawn(cube.Pos, world.Dimension)                      {}
func (s *Session) SendChargeItemComplete()                                       {}
func (s *Session) ResyncInventory()                                              {}
func (s *Session) CorrectMove(Controllable, mgl64.Vec3, mgl64.Vec3, uint64)      {}
func (s *Session) ViewRecipesUnlocked([]string)                                  {}
func (s *Session) ShowSkin(skin.Skin)                                            {}
func (s *Session) ViewSleepingPlayers(int, int)                                  {}
func (s *Session) ViewElderGuardianCurse(mgl64.Vec3)                             {}
func (s *Session) ViewSpectatedEntity(world.Entity)                              {}
func (s *Session) ViewItemCooldown(world.Item, time.Duration)                    {}
