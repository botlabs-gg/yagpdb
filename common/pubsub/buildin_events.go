package pubsub

import (
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/botlabs-gg/yagpdb/v2/common"
	"github.com/botlabs-gg/yagpdb/v2/common/cacheset"
	"github.com/botlabs-gg/yagpdb/v2/lib/discordgo"
	"github.com/mediocregopher/radix/v3"
)

// ipBlockProbeInterval is how often a long global pause is checked for having been lifted early. Every probe that
// still gets a 429 counts as another invalid request, so this stays well apart.
const ipBlockProbeInterval = 5 * time.Minute

var (
	probingIPBlock int32

	pausableMu       sync.Mutex
	pausableSessions []*discordgo.Session
	probePaths       = map[string]bool{"gateway": true}
)

// RegisterPausableSession makes a session other than the bot session follow the host wide pause on discord requests,
// and publishes its global 429s to the other nodes on the host.
func RegisterPausableSession(s *discordgo.Session) {
	pausableMu.Lock()
	pausableSessions = append(pausableSessions, s)
	pausableMu.Unlock()

	s.AddHandler(func(s *discordgo.Session, r *discordgo.RateLimit) {
		if r.Global {
			PublishRatelimit(r)
		}
	})
}

func sessionsToPause() []*discordgo.Session {
	pausableMu.Lock()
	defer pausableMu.Unlock()

	sessions := make([]*discordgo.Session, 0, len(pausableSessions)+1)
	if common.BotSession != nil {
		sessions = append(sessions, common.BotSession)
	}
	return append(sessions, pausableSessions...)
}

func pausedUntil() time.Time {
	var until time.Time
	for _, s := range sessionsToPause() {
		if u := s.Ratelimiter.GlobalTriggeredUntil(); u.After(until) {
			until = u
		}
	}
	return until
}

func liftPause(until time.Time) (lifted bool) {
	for _, s := range sessionsToPause() {
		if s.Ratelimiter.ClearGlobalTriggered(until) {
			lifted = true
		}
	}
	return lifted
}

// addProbePath makes the probe also check the area of the api a block was hit on, since a block can cover only some paths.
func addProbePath(bucket string) {
	area, _, _ := strings.Cut(strings.TrimPrefix(bucket, discordgo.EndpointAPI), "/")
	if area == "" || strings.Contains(area, ":") {
		return
	}

	pausableMu.Lock()
	probePaths[area+"/0"] = true
	pausableMu.Unlock()
}

func currentProbePaths() []string {
	pausableMu.Lock()
	defer pausableMu.Unlock()

	paths := make([]string, 0, len(probePaths))
	for p := range probePaths {
		paths = append(paths, p)
	}
	return paths
}

func resetProbePaths() {
	pausableMu.Lock()
	probePaths = map[string]bool{"gateway": true}
	pausableMu.Unlock()
}

var hostname string

func init() {
	h, err := os.Hostname()
	if err != nil {
		return
	}
	hostname = h
}

// PublishRatelimit publishes a new global ratelimit hit on discord
func PublishRatelimit(rl *discordgo.RateLimit) {
	logger.Warnf("Got global 429 on %s, pausing all discord requests from every node on host %s for %s", discordgo.RedactRequestURL(rl.Bucket), hostname, rl.RetryAfterDur())

	reset := time.Now().Add(rl.RetryAfterDur())
	err := Publish("global_ratelimit", -1, &globalRatelimitTriggeredEventData{
		Bucket:     rl.Bucket,
		Reset:      reset,
		SourceHost: hostname,
	})
	if err != nil {
		logger.WithError(err).Error("failed publishing global ratelimit")
	}

}

// probeIPBlock checks every ipBlockProbeInterval whether discord can be reached again while this host is paused, and
// lifts the pause on every node of the host once it can. Only one node per host probes each round.
func probeIPBlock() {
	if !atomic.CompareAndSwapInt32(&probingIPBlock, 0, 1) {
		return
	}
	defer atomic.StoreInt32(&probingIPBlock, 0)
	defer resetProbePaths()

	ticker := time.NewTicker(ipBlockProbeInterval)
	defer ticker.Stop()
	for range ticker.C {
		until := pausedUntil()
		if !until.After(time.Now()) {
			return
		}

		var claimed string
		err := common.RedisPool.Do(radix.FlatCmd(&claimed, "SET", fmt.Sprintf("global_ratelimit_probe:%s", hostname), 1, "EX", int(ipBlockProbeInterval.Seconds())-10, "NX"))
		if err != nil {
			logger.WithError(err).Error("failed claiming global ratelimit probe")
			continue
		}
		if claimed != "OK" {
			continue
		}

		paths := currentProbePaths()
		if !common.BotSession.ProbeAPIReachable(paths...) {
			logger.Warnf("Discord is still unreachable from host %s on %v, keeping all discord requests paused until %s", hostname, paths, until.UTC().Format(time.RFC3339))
			continue
		}

		logger.Warnf("Discord is reachable again from host %s on %v, lifting the global pause that was set until %s", hostname, paths, until.UTC().Format(time.RFC3339))
		err = Publish("global_ratelimit_lifted", -1, &globalRatelimitLiftedEventData{Until: until, SourceHost: hostname})
		if err != nil {
			logger.WithError(err).Error("failed publishing global ratelimit lift")
			liftPause(until)
		}
		return
	}
}

type globalRatelimitLiftedEventData struct {
	Until      time.Time `json:"until"`
	SourceHost string    `json:"source_host"`
}

func handleGlobalRatelimitLiftedPubsub(evt *Event) {
	data := evt.Data.(*globalRatelimitLiftedEventData)
	if data.SourceHost == "" || hostname == "" || data.SourceHost != hostname {
		return
	}
	if liftPause(data.Until) {
		logger.Warnf("Resuming discord requests, a node on this host found discord reachable again")
	}
}

type globalRatelimitTriggeredEventData struct {
	Reset      time.Time `json:"reset"`
	Bucket     string    `json:"bucket"`
	SourceHost string    `json:"source_host"`
}

func handleGlobalRatelimtPusub(evt *Event) {
	data := evt.Data.(*globalRatelimitTriggeredEventData)
	if data.SourceHost == "" || hostname == "" || data.SourceHost != hostname {
		return
	}
	logger.Warnf("Pausing all discord requests until %s, a node on this host got a global 429 on %s", data.Reset.UTC().Format(time.RFC3339), discordgo.RedactRequestURL(data.Bucket))
	for _, s := range sessionsToPause() {
		s.Ratelimiter.SetGlobalTriggered(data.Reset)
	}

	if time.Until(data.Reset) > ipBlockProbeInterval {
		addProbePath(data.Bucket)
		go probeIPBlock()
	}
}

func handleEvictCoreConfigCache(evt *Event) {
	common.CoreServerConfigCache.Delete(int(evt.TargetGuildInt))
}

type evictCacheSetData struct {
	Name string          `json:"name"`
	Key  json.RawMessage `json:"key"`
}

func handleEvictCacheSet(evt *Event) {
	cast := evt.Data.(*evictCacheSetData)
	if slot := common.CacheSet.FindSlot(cast.Name); slot != nil {
		t := slot.NewKey()
		err := json.Unmarshal(cast.Key, t)
		if err != nil {
			logger.WithError(err).Error("failed unmarshaling CacheSet key")
		}

		keyConv := reflect.Indirect(reflect.ValueOf(t)).Interface()
		slot.Delete(keyConv)
	}
}

// EvictCacheSet sends a pubsub to evict the key on slot on all nodes if guildID is set to -1, otherwise the bot worker for that guild is the only one that handles it
func EvictCacheSet(slot *cacheset.Slot, key any) {
	slot.Delete(key)

	marshalledKey, err := json.Marshal(key)
	if err != nil {
		logger.WithError(err).Error("failed marshaling CacheSet key")
		return
	}

	err = Publish("evict_cache_set", -1, &evictCacheSetData{
		Name: slot.Name(),
		Key:  marshalledKey,
	})
	if err != nil {
		logger.WithError(err).Error("failed publishing guild cache eviction")
	}
}
