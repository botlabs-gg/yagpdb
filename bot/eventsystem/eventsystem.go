package eventsystem

//go:generate go run gen/events_gen.go -o events.go

import (
	"context"
	"errors"
	"fmt"
	"runtime/debug"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/botlabs-gg/yagpdb/v2/common"
	"github.com/botlabs-gg/yagpdb/v2/common/featureflags"
	"github.com/botlabs-gg/yagpdb/v2/lib/discordgo"
	"github.com/botlabs-gg/yagpdb/v2/lib/dstate"
	"github.com/sirupsen/logrus"
)

var DiscordState dstate.StateTracker

func init() {
	for i := range handlers {
		handlers[i] = make([][]*Handler, 3)
	}
}

type HandlerFunc func(evtData *EventData) (retry bool, err error)
type HandlerFuncLegacy func(evtData *EventData)

type Handler struct {
	Plugin  common.Plugin
	F       HandlerFunc
	FLegacy HandlerFuncLegacy
}

type EventData struct {
	EvtInterface      any
	Type              Event
	ctx               context.Context
	Session           *discordgo.Session
	GuildFeatureFlags []string

	GS *dstate.GuildSet // Guaranteed to be available for guild events, except creates and deletes

	cancelled *int32
}

func (e *EventData) Clone() *EventData {
	return &EventData{
		EvtInterface:      e.EvtInterface,
		Type:              e.Type,
		ctx:               e.ctx,
		Session:           e.Session,
		GuildFeatureFlags: e.GuildFeatureFlags,
		GS:                e.GS,
		cancelled:         e.cancelled,
	}
}

func NewEventData(session *discordgo.Session, t Event, evtInterface any) *EventData {
	return &EventData{
		EvtInterface: evtInterface,
		Type:         t,
		Session:      session,
		cancelled:    new(int32),
	}
}
func (e *EventData) Cancel() {
	atomic.StoreInt32(e.cancelled, 1)
}

func (e *EventData) Context() context.Context {
	if e.ctx == nil {
		return context.Background()
	}

	return e.ctx
}

func (e *EventData) WithContext(ctx context.Context) *EventData {
	cop := e.Clone()
	cop.ctx = ctx
	return cop
}

// HasFeatureFlag returns true if the guild the event came from has the provided feature flag
func (e *EventData) HasFeatureFlag(flag string) bool {
	return slices.Contains(e.GuildFeatureFlags, flag)
}

// EmitEvent emits an event
func EmitEvent(data *EventData, evt Event) {
	h := handlers[evt]

	runEvents(h[0], data)
	runEvents(h[1], data)

	data = data.Clone()

	// re-fetch state info after state had been updated
	if guildEvt, ok := data.EvtInterface.(discordgo.GuildEvent); ok {
		id := guildEvt.GetGuildID()
		if id != 0 {
			newGS := DiscordState.GetGuild(id)

			// If guild state is not available for any guild related events, except creates and deletes, do not run the handlers
			if newGS == nil && data.Type != EventGuildDelete {
				logrus.Debugf("Skipped event as guild state info is not available: %v, %d", data.Type, guildEvt.GetGuildID())
				return
			}

			if newGS != nil {
				data.GS = newGS
			}
		}
	}

	if mu, ok := data.EvtInterface.(*discordgo.MessageUpdate); ok {

		if mu.EditedTimestamp == "" {
			logrus.Debugf("Skipped event as message update wasn't really an edit: guild_id: %d, channel_id: %d, message_id: %d, editedAt: %s", mu.GuildID, mu.ChannelID, mu.ID, mu.EditedTimestamp)
			return
		}

		editedTime, err := mu.EditedTimestamp.Parse()
		if err != nil {
			logrus.WithError(err).Errorf("Failed to parse edited timestamp guild_id: %d, channel_id: %d, message_id: %d, editedAt: %s", mu.GuildID, mu.ChannelID, mu.ID, mu.EditedTimestamp)
		}

		// Check if the message was edited more than a minute ago
		if time.Since(editedTime) > time.Minute {
			logrus.Debugf("Stale Edited Message! guild_id: %d, channel_id: %d, message_id: %d, editedAt: %s", mu.GuildID, mu.ChannelID, mu.ID, mu.EditedTimestamp)
			return
		}
	}

	if len(h[2]) > 0 {
		go func() {
			defer func() {
				if errI := recover(); errI != nil {
					stack := string(debug.Stack())

					var err error
					switch t := errI.(type) {
					case error:
						err = t
					case string:
						err = errors.New(t)
					default:
						err = fmt.Errorf("unknown error: %v", t)
					}
					logrus.WithError(err).WithField("evt", data.Type.String()).Error("Recovered from panic in event handler\n" + stack)
				}
			}()

			runEvents(h[2], data)
		}()
	}
}

func runEvents(h []*Handler, data *EventData) {

	retryCount := 0
	for _, v := range h {
		retry := true
		sleepTime := 500 * time.Millisecond
		first := true
		for retry && retryCount < 5 {
			if atomic.LoadInt32(data.cancelled) != 0 {
				return
			}

			// Sleep a bit between retries
			// will retry up to 5 times (rc = 4)
			// total time would be 8 seconds
			if retry && !first {
				retryCount++
				time.Sleep(sleepTime)
				sleepTime *= 2
			}

			first = false

			if v.F != nil {
				var err error
				retry, err = v.F(data)

				guildID := int64(0)
				if guildIDProvider, ok := data.EvtInterface.(discordgo.GuildEvent); ok {
					guildID = guildIDProvider.GetGuildID()
				}
				if err != nil {
					logrus.WithField("guild", guildID).WithField("evt", data.Type.String()).Errorf("%s: An error occured in a discord event handler: %+v", v.Plugin.PluginInfo().SysName, err)
				}

				if retry {
					logrus.WithField("guild", guildID).WithField("evt", data.Type.String()).Errorf("%s: Retrying event handler... %dc", v.Plugin.PluginInfo().SysName, retryCount)
				}

			} else {
				retry = false
				v.FLegacy(data)
			}

		}
	}
}

type Order int

const (
	// Ran first, syncrounously, before changes from the event is applied to state
	OrderSyncPreState Order = 0
	// Ran second, syncrounsly, after state changes have been applied
	OrderSyncPostState Order = 1
	// Ran last, asyncrounously, most handlers should use this unless you need something else in special circumstances
	OrderAsyncPostState Order = 2
)

// AddHandler adds a event handler
func AddHandlerLegacy(p common.Plugin, handler HandlerFuncLegacy, order Order, evts ...Event) {
	h := &Handler{
		FLegacy: handler,
		Plugin:  p,
	}

	// check if one of them is EventAll
	if slices.Contains(evts, EventAll) {
		for _, e := range AllDiscordEvents {
			handlers[e][int(order)] = append(handlers[e][int(order)], h)
		}

		// If one of the events is all, then there's not point in passing more
		return
	}

	for _, evt := range evts {
		handlers[evt][int(order)] = append(handlers[evt][int(order)], h)
	}
}

// AddHandlerFirst adds handlers using the OrderSyncPreState order
func AddHandlerFirstLegacy(p common.Plugin, handler HandlerFuncLegacy, evts ...Event) {
	AddHandlerLegacy(p, handler, OrderSyncPreState, evts...)
}

// AddHandlerSecond adds handlers using the OrderSyncPostState order
func AddHandlerSecondLegacy(p common.Plugin, handler HandlerFuncLegacy, evts ...Event) {
	AddHandlerLegacy(p, handler, OrderSyncPostState, evts...)
}

// AddHandlerAsyncLast adds handlers using the OrderAsyncPostState order
func AddHandlerAsyncLastLegacy(p common.Plugin, handler HandlerFuncLegacy, evts ...Event) {
	AddHandlerLegacy(p, handler, OrderAsyncPostState, evts...)
}

// AddHandler adds a event handler
func AddHandler(p common.Plugin, handler HandlerFunc, order Order, evts ...Event) {
	h := &Handler{
		F:      handler,
		Plugin: p,
	}

	// check if one of them is EventAll
	if slices.Contains(evts, EventAll) {
		for _, e := range AllDiscordEvents {
			handlers[e][int(order)] = append(handlers[e][int(order)], h)
		}

		// If one of the events is all, then there's not point in passing more
		return
	}

	for _, evt := range evts {
		handlers[evt][int(order)] = append(handlers[evt][int(order)], h)
	}
}

// AddHandlerFirst adds handlers using the OrderSyncPreState order
func AddHandlerFirst(p common.Plugin, handler HandlerFunc, evts ...Event) {
	AddHandler(p, handler, OrderSyncPreState, evts...)
}

// AddHandlerSecond adds handlers using the OrderSyncPostState order
func AddHandlerSecond(p common.Plugin, handler HandlerFunc, evts ...Event) {
	AddHandler(p, handler, OrderSyncPostState, evts...)
}

// AddHandlerAsyncLast adds handlers using the OrderAsyncPostState order
func AddHandlerAsyncLast(p common.Plugin, handler HandlerFunc, evts ...Event) {
	AddHandler(p, handler, OrderAsyncPostState, evts...)
}

func HandleEvent(s *discordgo.Session, evt any) {
	var evtData = &EventData{
		Session:      s,
		EvtInterface: evt,
		cancelled:    new(int32),
	}

	ctx := context.WithValue(context.Background(), common.ContextKeyDiscordSession, s)
	evtData.ctx = ctx

	fillEvent(evtData)

	if s == nil {
		handleEvent(evtData)
		return
	}

	queueEvent(evtData)
}

func QueueEventNonDiscord(evtData *EventData) {
	if evtData.Session != nil {
		ctx := context.WithValue(evtData.Context(), common.ContextKeyDiscordSession, evtData.Session)
		evtData.ctx = ctx
	} else {
		handleEvent(evtData)
		return
	}

	queueEvent(evtData)
}

// droppableEvents are the only events thrown away when a shard's queue is full. they
// are high volume and purely informational, so losing one costs nothing but slightly
// stale presence or typing info.
//
// everything else has to be delivered. GuildCreate in particular is the only thing that
// marks a guild available again after READY lists it as unavailable, so dropping one
// leaves that guild unavailable in state until the next full reconnect.
var droppableEvents = []Event{
	EventPresenceUpdate,
	EventTypingStart,
}

func queueEvent(evtData *EventData) {
	s := evtData.Session
	if s.ShardID >= len(workers) || workers[s.ShardID] == nil {
		logrus.Errorf("bad shard event: sid: %d, len: %d", s.ShardID, len(workers))
		return
	}

	select {
	case workers[s.ShardID] <- evtData:
		return
	default:
	}

	if slices.Contains(droppableEvents, evtData.Type) {
		droppedEvents.record(evtData)
		return
	}

	// this blocks the gateway reader for this shard until the worker catches up. the
	// heartbeater and the writer run on their own goroutines, so the connection stays
	// alive and this ends up as backpressure on the socket rather than a lost event.
	blockedEvents.record(evtData)
	workers[s.ShardID] <- evtData
}

type queuePressureKey struct {
	shardID int
	evt     Event
}

type queuePressureCounter struct {
	mu     sync.Mutex
	counts map[queuePressureKey]int64
}

func (c *queuePressureCounter) record(evtData *EventData) {
	key := queuePressureKey{shardID: evtData.Session.ShardID, evt: evtData.Type}

	c.mu.Lock()
	c.counts[key]++
	c.mu.Unlock()
}

func (c *queuePressureCounter) take() map[queuePressureKey]int64 {
	c.mu.Lock()
	defer c.mu.Unlock()

	snapshot := c.counts
	c.counts = make(map[queuePressureKey]int64)
	return snapshot
}

var (
	droppedEvents = &queuePressureCounter{counts: make(map[queuePressureKey]int64)}
	blockedEvents = &queuePressureCounter{counts: make(map[queuePressureKey]int64)}
)

func logQueuePressure(interval time.Duration) {
	ticker := time.NewTicker(interval)
	for range ticker.C {
		logQueuePressureSnapshot("dropped", droppedEvents.take(), interval)
		logQueuePressureSnapshot("waited to queue", blockedEvents.take(), interval)
	}
}

func logQueuePressureSnapshot(what string, snapshot map[queuePressureKey]int64, interval time.Duration) {
	if len(snapshot) < 1 {
		return
	}

	total := int64(0)
	perShard := make(map[int]int64, len(snapshot))
	for key, count := range snapshot {
		total += count
		perShard[key.shardID] += count
	}

	worstShard, worstCount := 0, int64(-1)
	for shardID, count := range perShard {
		if count > worstCount {
			worstShard, worstCount = shardID, count
		}
	}

	var worstEvt Event
	worstEvtCount := int64(-1)
	for key, count := range snapshot {
		if key.shardID == worstShard && count > worstEvtCount {
			worstEvt, worstEvtCount = key.evt, count
		}
	}

	logrus.Warnf("event queues full, %s %d events across %d shards in the last %s, worst shard %d with %d (mostly %s)",
		what, total, len(perShard), interval, worstShard, worstCount, worstEvt)
}

// CS is the same as calling d.GS.GetChannel
func (d *EventData) CS() *dstate.ChannelState {

	if channelEvt, ok := d.EvtInterface.(discordgo.ChannelEvent); ok {
		if d.GS != nil {
			return d.GS.GetChannel(channelEvt.GetChannelID())
		}
	}

	return nil
}

// CS is the same as calling d.GS.GetChannelOrThread
func (d *EventData) CSOrThread() *dstate.ChannelState {

	if channelEvt, ok := d.EvtInterface.(discordgo.ChannelEvent); ok {
		if d.GS != nil {
			return d.GS.GetChannelOrThread(channelEvt.GetChannelID())
		}
	}

	return nil
}

// RequireCSMW will only call the inner handler if a channel state is available
func RequireCSMW(inner HandlerFunc) HandlerFunc {
	return func(evt *EventData) (retry bool, err error) {
		if evt.CS() == nil {
			return false, nil
		}

		return inner(evt)
	}
}

var workers []chan *EventData

func InitWorkers(totalShards int) {

	workers = make([]chan *EventData, totalShards)
	for i := range workers {
		workers[i] = make(chan *EventData, 1000)
		go eventWorker(workers[i])
	}

	go logQueuePressure(time.Second * 10)
}

func eventWorker(ch chan *EventData) {
	for evt := range ch {
		handleEvent(evt)
	}
}

func handleEvent(evtData *EventData) {
	// armed before the guild lookup too, this runs on the shard's only event worker
	defer func() {
		if err := recover(); err != nil {
			stack := string(debug.Stack())
			logrus.WithField(logrus.ErrorKey, err).WithField("evt", evtData.Type.String()).Error("Recovered from panic in event handler\n" + stack)
		}
	}()

	// fill in guild state if applicable
	if guildEvt, ok := evtData.EvtInterface.(discordgo.GuildEvent); ok {
		id := guildEvt.GetGuildID()
		if id != 0 {
			evtData.GS = DiscordState.GetGuild(id)

			// If guild state is not available for any guild related events, except creates and deletes, do not run the handlers
			if evtData.GS == nil && evtData.Type != EventGuildCreate && evtData.Type != EventGuildDelete {
				logrus.Debugf("Skipped event as guild state info is not available: %v, %d", evtData.Type, guildEvt.GetGuildID())
				return
			}

			flags, err := featureflags.RetryGetGuildFlags(id)
			if err == nil {
				evtData.GuildFeatureFlags = flags
			}
		}
	}

	EmitEvent(evtData, EventAllPre)
	EmitEvent(evtData, evtData.Type)
	EmitEvent(evtData, EventAllPost)

}
