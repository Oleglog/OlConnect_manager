package admin

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/openlibrecommunity/olcrtc/internal/logger"
)

// Instance represents an olcrtc server instance.
//
// Secret fields follow a mask-with-flag pattern: the actual value is not
// returned in list/detail responses; instead, a boolean flag (HasPassword)
// signals presence and a separate authenticated endpoint exposes the raw
// value when needed (e.g. /api/instances/{id}/room-password).
type Instance struct {
	ID                      int    `json:"id"`
	Label                   string `json:"label"`
	Carrier                 string `json:"carrier"`
	Transport               string `json:"transport"`
	RoomID                  string `json:"room_id"`
	ClientID                string `json:"client_id"`
	HasAuthToken            bool   `json:"has_auth_token"`
	AuthTokenExpiresAt      int64  `json:"auth_token_expires_at,omitempty"`
	AuthTokenExpired        bool   `json:"auth_token_expired"`
	HasOpenFluxKey          bool   `json:"has_openflux_key"`
	OpenFluxKey             string `json:"openflux_key,omitempty"`
	OpenFluxCodec           string `json:"openflux_codec,omitempty"`
	HasB24Cookies           bool   `json:"has_b24_cookies"`
	B24Sessid               string `json:"b24_sessid,omitempty"`
	B24ChatID               string `json:"b24_chat_id,omitempty"`
	Name                    string `json:"name"`
	Status                  string `json:"status"`
	Uptime                  string `json:"uptime"`
	URI                     string `json:"uri"`
	SubscriptionURI         string `json:"subscription_uri"`
	SocksProxy              string `json:"socks_proxy"`
	WarpProxy               string `json:"warp_proxy"`
	DNS                     string `json:"dns"`
	Debug                   bool   `json:"debug"`
	JitsiBridgeMode         string `json:"jitsi_bridge_mode"`
	JitsiSCTPMaxMessageSize string `json:"jitsi_sctp_max_message_size"`
	TrafficMaxPayloadSize   string `json:"traffic_max_payload_size"`
	TrafficMinDelay         string `json:"traffic_min_delay"`
	TrafficMaxDelay         string `json:"traffic_max_delay"`
	VP8FPS                  string `json:"vp8_fps"`
	VP8Batch                string `json:"vp8_batch"`
	ActivePeers             int    `json:"active_peers"`
	UsageKnown              bool   `json:"usage_known"`
	OldestConnectedAt       string `json:"oldest_connected_at,omitempty"`
	UsageUpdatedAt          string `json:"usage_updated_at,omitempty"`
	// History is the last hour of the channel as the panel draws it: one slot per
	// minute, oldest first, empty until the first minute is recorded.
	// HistorySince is the timestamp of its first slot (0 when there is none) and
	// HistoryComplete says whether the ring already covers all 60 minutes.
	History         []InstanceHistorySlot `json:"history"`
	HistorySince    int64                 `json:"history_since"`
	HistoryComplete bool                  `json:"history_complete"`
}

func (s *Server) handleInstancesList(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		s.listInstances(w, r)
	case http.MethodPost:
		s.createInstance(w, r)
	default:
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleInstances(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/api/instances/")
	parts := strings.SplitN(path, "/", 3)
	if len(parts) < 1 {
		http.Error(w, "Not Found", http.StatusNotFound)
		return
	}
	id, err := strconv.Atoi(parts[0])
	if err != nil {
		http.Error(w, "Bad Request", http.StatusBadRequest)
		return
	}

	if len(parts) == 1 {
		switch r.Method {
		case http.MethodGet:
			s.getInstance(w, id)
		case http.MethodDelete:
			s.deleteInstance(w, id)
		case http.MethodPut:
			s.updateInstanceConfig(w, r, id)
		default:
			http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		}
		return
	}

	action := parts[1]
	switch action {
	case "uri":
		if r.Method == http.MethodGet {
			s.getInstanceURI(w, id)
		} else {
			http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		}
	case "qr":
		if r.Method == http.MethodGet {
			s.getInstanceQR(w, id)
		} else {
			http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		}
	case "restart":
		if r.Method == http.MethodPost {
			s.restartInstance(w, id)
		} else {
			http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		}
	case "stop":
		if r.Method == http.MethodPost {
			s.stopInstance(w, id)
		} else {
			http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		}
	case "start":
		if r.Method == http.MethodPost {
			s.startInstance(w, id)
		} else {
			http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		}
	case "config":
		if r.Method == http.MethodPut {
			s.updateInstanceConfig(w, r, id)
		} else {
			http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		}
	case "rotate-key":
		if r.Method == http.MethodPost {
			s.rotateKey(w, id)
		} else {
			http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		}
	case "rotate-room":
		if r.Method == http.MethodPost {
			s.rotateRoom(w, id)
		} else {
			http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		}
	case "rotate-client-id":
		if r.Method == http.MethodPost {
			s.rotateClientID(w, id)
		} else {
			http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		}
	case "ping":
		if r.Method == http.MethodPost {
			s.pingInstance(w, id)
		} else {
			http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		}
	default:
		http.Error(w, "Not Found", http.StatusNotFound)
	}
}

func (s *Server) listInstances(w http.ResponseWriter, r *http.Request) {
	ids, err := ListInstances(s.cfg.ConfigDir)
	if err != nil {
		logger.Errorf("listInstances: %v", err)
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return
	}

	var result []Instance
	for _, id := range ids {
		inst := s.buildInstance(id)
		result = append(result, inst)
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) getInstance(w http.ResponseWriter, id int) {
	inst := s.buildInstance(id)
	if inst.RoomID == "" && inst.Name == "" {
		http.Error(w, "Not Found", http.StatusNotFound)
		return
	}
	writeJSON(w, http.StatusOK, inst)
}

func (s *Server) createInstance(w http.ResponseWriter, r *http.Request) {
	ids, _ := ListInstances(s.cfg.ConfigDir)
	maxID := 0
	for _, id := range ids {
		if id > maxID {
			maxID = id
		}
	}
	newID := maxID + 1

	envPath := InstanceEnvPath(s.cfg.ConfigDir, newID)
	keyPath := InstanceKeyPath(s.cfg.ConfigDir, newID)

	// Parse optional body for initial config.
	carrier := "jitsi"
	transport := "datachannel"
	name := ""
	roomID := ""
	vp8FPS := "120"
	vp8Batch := "64"
	dns := ""
	socksProxy := ""
	warpProxy := ""
	jitsiBridgeMode := "auto"
	jitsiSCTPMaxMessageSize := ""
	trafficMaxPayloadSize := ""
	trafficMinDelay := ""
	trafficMaxDelay := ""
	authToken := ""
	openfluxKey := ""
	openfluxCodec := "batched"
	b24cookies := ""
	b24sessid := ""
	b24chatID := ""
	if r.Body != nil {
		var req struct {
			Carrier                 string `json:"carrier"`
			Transport               string `json:"transport"`
			Name                    string `json:"name"`
			RoomID                  string `json:"room_id"`
			AuthToken               string `json:"auth_token"`
			OpenFluxKey             string `json:"openflux_key"`
			OpenFluxCodec           string `json:"openflux_codec"`
			B24Cookies              string `json:"b24_cookies"`
			B24Sessid               string `json:"b24_sessid"`
			B24ChatID               string `json:"b24_chat_id"`
			VP8FPS                  any    `json:"vp8_fps"`
			VP8Batch                any    `json:"vp8_batch"`
			DNS                     string `json:"dns"`
			SocksProxy              string `json:"socks_proxy"`
			WarpProxy               string `json:"warp_proxy"`
			JitsiBridgeMode         string `json:"jitsi_bridge_mode"`
			JitsiSCTPMaxMessageSize string `json:"jitsi_sctp_max_message_size"`
			TrafficMaxPayloadSize   string `json:"traffic_max_payload_size"`
			TrafficMinDelay         string `json:"traffic_min_delay"`
			TrafficMaxDelay         string `json:"traffic_max_delay"`
		}
		if err := readJSON(r, &req); err == nil {
			if req.Carrier != "" {
				carrier = req.Carrier
			}
			if req.Transport != "" {
				transport = req.Transport
			}
			if req.Name != "" {
				name = req.Name
			}
			roomID = req.RoomID
			authToken = strings.TrimSpace(req.AuthToken)
			openfluxKey = strings.TrimSpace(req.OpenFluxKey)
			b24cookies = strings.TrimSpace(req.B24Cookies)
			b24sessid = strings.TrimSpace(req.B24Sessid)
			b24chatID = strings.TrimSpace(req.B24ChatID)
			if strings.TrimSpace(req.OpenFluxCodec) != "" {
				openfluxCodec = strings.TrimSpace(strings.ToLower(req.OpenFluxCodec))
			}
			if req.VP8FPS != nil {
				vp8FPS = sanitizeUnsignedAny(req.VP8FPS)
			}
			if req.VP8Batch != nil {
				vp8Batch = sanitizeUnsignedAny(req.VP8Batch)
			}
			dns = strings.TrimSpace(req.DNS)
			socksProxy = strings.TrimSpace(req.SocksProxy)
			warpProxy = strings.TrimSpace(req.WarpProxy)
			if req.JitsiBridgeMode != "" {
				jitsiBridgeMode = normalizeJitsiBridgeMode(req.JitsiBridgeMode)
			}
			jitsiSCTPMaxMessageSize = sanitizeUnsignedString(req.JitsiSCTPMaxMessageSize)
			trafficMaxPayloadSize = sanitizeUnsignedString(req.TrafficMaxPayloadSize)
			trafficMinDelay = strings.TrimSpace(req.TrafficMinDelay)
			trafficMaxDelay = strings.TrimSpace(req.TrafficMaxDelay)
		}
	}

	roomID = strings.TrimSpace(roomID)
	if name == "" {
		if carrier == "openflux" {
			if transport == "mailru" || strings.Contains(roomID, "mail.ru") {
				name = "OpenFlux Mail.ru"
			} else if transport == "avito" || strings.Contains(roomID, "avito.ru") {
				name = "OpenFlux Avito"
			} else if transport == "cups" || transport == "cupsonline" || strings.Contains(roomID, "cups.online") {
				name = "OpenFlux Cups"
			} else if transport == "boards" || transport == "board" || strings.Contains(roomID, "boards.yandex.ru") {
				name = "OpenFlux Boards"
			} else if transport == "bitrix24" || transport == "bitrix" || strings.Contains(roomID, "bitrix24") {
				name = "OpenFlux Bitrix24"
			} else if transport == "telemost" || strings.Contains(roomID, "telemost.yandex.ru") {
				name = "OpenFlux Telemost"
			} else if transport == "vyandex" || transport == "volga" || strings.Contains(roomID, "/edit/d/") {
				name = "OpenFlux Volga"
			} else {
				name = "OpenFlux Yandex"
			}
		} else {
			name = fmt.Sprintf("%s_olcrtc_%d", carrier, newID+1)
		}
	}
	if !isCarrierTransportCompatible(carrier, transport) {
		http.Error(w, "incompatible carrier and transport: "+carrier+"+"+transport, http.StatusBadRequest)
		return
	}
	if carrier == "wbstream" && (roomID == "" || roomID == "any") {
		http.Error(w, "wbstream requires a Room ID", http.StatusBadRequest)
		return
	}
	if carrier == "openflux" && (roomID == "" || (!strings.HasPrefix(roomID, "http://") && !strings.HasPrefix(roomID, "https://"))) && !((transport == "cups" || transport == "cupsonline" || transport == "avito") && (roomID == "" || roomID == "auto")) {
		http.Error(w, "openflux requires a valid Document URL (https://...)", http.StatusBadRequest)
		return
	}
	if err := os.MkdirAll(filepath.Dir(keyPath), 0755); err != nil {
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return
	}
	if err := os.WriteFile(keyPath, []byte(hex.EncodeToString(key)), 0600); err != nil {
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return
	}

	vals := make(map[string]string)
	vals["OLCRTC_CARRIER"] = carrier
	vals["OLCRTC_TRANSPORT"] = transport
	vals["OLCRTC_KEY"] = hex.EncodeToString(key)
	vals["OLCRTC_NAME"] = name
	vals["OLCRTC_ROOM_ID"] = roomID
	vals["OLCRTC_CLIENT_ID"] = uuid.NewString()
	if authToken != "" {
		vals["OLCRTC_AUTH_TOKEN"] = authToken
	}
	if carrier == "openflux" {
		if openfluxKey != "" {
			vals["OLCRTC_OPENFLUX_KEY"] = openfluxKey
		}
		if b24cookies != "" {
			vals["OLCRTC_B24_COOKIES"] = b24cookies
		}
		if b24sessid != "" {
			vals["OLCRTC_B24_SESSID"] = b24sessid
		}
		if b24chatID != "" {
			vals["OLCRTC_B24_CHAT_ID"] = b24chatID
		}
		codec := "batched"
		if openfluxCodec != "" {
			codec = openfluxCodec
		}
		vals["OLCRTC_OPENFLUX_CODEC"] = codec
		vals["OLCRTC_CODEC"] = codec
		vals["OLCRTC_OPENFLUX_MODE"] = "l3"
	}
	vals["OLCRTC_JITSI_BRIDGE_MODE"] = jitsiBridgeMode
	if jitsiSCTPMaxMessageSize != "" {
		vals["OLCRTC_JITSI_SCTP_MAX_MESSAGE_SIZE"] = jitsiSCTPMaxMessageSize
	}
	vals["OLCRTC_VP8_FPS"] = vp8FPS
	vals["OLCRTC_VP8_BATCH"] = vp8Batch
	if dns != "" {
		vals["OLCRTC_DNS"] = dns
	}
	if socksProxy != "" {
		vals["OLCRTC_SOCKS_PROXY"] = socksProxy
	}
	if warpProxy != "" {
		vals["OLCRTC_WARP_PROXY"] = warpProxy
	}
	if trafficMaxPayloadSize != "" {
		vals["OLCRTC_TRAFFIC_MAX_PAYLOAD"] = trafficMaxPayloadSize
	}
	if trafficMinDelay != "" {
		vals["OLCRTC_TRAFFIC_MIN_DELAY"] = trafficMinDelay
	}
	if trafficMaxDelay != "" {
		vals["OLCRTC_TRAFFIC_MAX_DELAY"] = trafficMaxDelay
	}
	delete(vals, "OLCRTC_ROOM_PASSWORD")
	if err := WriteInstanceEnv(envPath, vals); err != nil {
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return
	}
	if carrier == "wbstream" && authToken != "" {
		s.saveWBAccountToken(authToken)
	}

	svc := InstanceService(newID)
	_ = SystemctlStart(svc)
	if carrier == "openflux" && isOpenFluxAutoRoomTransport(transport) && (roomID == "" || roomID == "auto") {
		s.waitOpenFluxAutoRoom(newID, envPath, transport, 15*time.Second)
	}
	writeJSON(w, http.StatusCreated, s.buildInstance(newID))
}

func (s *Server) deleteInstance(w http.ResponseWriter, id int) {
	if id == 0 {
		http.Error(w, "Cannot delete main instance", http.StatusBadRequest)
		return
	}
	updatedSubscriptions, removedEntries, err := s.removeLinkedSubscriptionInstance(id)
	if err != nil {
		http.Error(w, "Cannot remove instance from subscriptions: "+err.Error(), http.StatusBadGateway)
		return
	}
	svc := InstanceService(id)
	if err := SystemctlRemoveInstance(svc); err != nil {
		logger.Errorf("remove instance service %s: %v", svc, err)
		http.Error(w, "Cannot remove instance systemd service: "+err.Error(), http.StatusInternalServerError)
		return
	}

	envPath := InstanceEnvPath(s.cfg.ConfigDir, id)
	keyPath := InstanceKeyPath(s.cfg.ConfigDir, id)
	_ = os.Remove(envPath)
	_ = os.Remove(keyPath)

	// Remove directory if empty.
	dir := filepath.Dir(envPath)
	_ = os.Remove(dir)

	writeJSON(w, http.StatusOK, map[string]any{
		"deleted":                      id,
		"removed_subscription_entries": removedEntries,
		"updated_subscriptions":        updatedSubscriptions,
	})
}

func (s *Server) updateInstanceConfig(w http.ResponseWriter, r *http.Request, id int) {
	var req map[string]any
	if err := readJSON(r, &req); err != nil {
		http.Error(w, "Bad Request", http.StatusBadRequest)
		return
	}

	envPath := InstanceEnvPath(s.cfg.ConfigDir, id)
	updates := buildInstanceConfigUpdates(req)

	// Validate that wbstream has a non-empty Room ID. WB Stream no longer
	// auto-creates rooms; the server would otherwise refuse to start with
	// ErrRoomIDRequired. Legacy instances created before the issue #52 matrix
	// (seichannel/videochannel) keep working untouched; the check below only
	// rejects transitions between stored and requested incompatible combos.
	effective := ReadInstanceEnv(envPath)
	stored := ReadInstanceEnv(envPath)
	for k, v := range updates {
		effective[k] = v
	}
	carrier := effective["OLCRTC_CARRIER"]
	if carrier == "" {
		carrier = effective["OLCRTC_PROVIDER"]
	}
	transport := effective["OLCRTC_TRANSPORT"]
	storedCarrier := stored["OLCRTC_CARRIER"]
	if storedCarrier == "" {
		storedCarrier = stored["OLCRTC_PROVIDER"]
	}
	storedTransport := stored["OLCRTC_TRANSPORT"]
	storedCompatible := isCarrierTransportCompatible(storedCarrier, storedTransport)
	if !isCarrierTransportCompatible(carrier, transport) && (storedCompatible || carrier != storedCarrier || transport != storedTransport) {
		http.Error(w, "incompatible carrier and transport: "+carrier+"+"+transport, http.StatusBadRequest)
		return
	}
	room := effective["OLCRTC_ROOM_ID"]
	if carrier == "wbstream" && (room == "" || room == "any") {
		http.Error(w, "wbstream requires a Room ID — WB Stream no longer auto-creates rooms; create one at https://stream.wb.ru and paste it into Room ID", http.StatusBadRequest)
		return
	}
	if carrier == "openflux" && (room == "" || (!strings.HasPrefix(room, "http://") && !strings.HasPrefix(room, "https://"))) && !((transport == "cups" || transport == "cupsonline" || transport == "avito") && (room == "" || room == "auto")) {
		http.Error(w, "openflux requires a valid Document URL (https://...)", http.StatusBadRequest)
		return
	}

	if err := WriteInstanceEnv(envPath, updates); err != nil {
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return
	}
	if carrier == "wbstream" {
		s.saveWBAccountToken(effective["OLCRTC_AUTH_TOKEN"])
	}

	// Restart service.
	svc := InstanceService(id)
	_ = SystemctlRestart(svc)
	if carrier == "openflux" && isOpenFluxAutoRoomTransport(transport) && (room == "" || room == "auto") {
		s.waitOpenFluxAutoRoom(id, envPath, transport, 15*time.Second)
	}

	inst := s.buildInstance(id)
	if inst.SubscriptionURI != "" {
		_ = s.refreshLinkedSubscriptionInstance(id, inst.SubscriptionURI)
	}

	writeJSON(w, http.StatusOK, inst)
}

// buildInstanceConfigUpdates maps a parsed config request body to the
// OLCRTC_* env keys WriteInstanceEnv expects. client_id is intentionally NOT
// accepted from the request body to prevent typos / accidental overrides; it
// is rotated only via the dedicated /rotate-client-id endpoint and seeded by
// createInstance / buildInstance lazy-migration.
func buildInstanceConfigUpdates(req map[string]any) map[string]string {
	updates := make(map[string]string)
	if v, ok := req["carrier"].(string); ok {
		updates["OLCRTC_CARRIER"] = v
	}
	if v, ok := req["transport"].(string); ok {
		updates["OLCRTC_TRANSPORT"] = v
	}
	if v, ok := req["name"].(string); ok {
		updates["OLCRTC_NAME"] = v
	}
	if v, ok := req["room_id"].(string); ok {
		updates["OLCRTC_ROOM_ID"] = strings.TrimSpace(v)
	}
	if v, ok := req["auth_token"].(string); ok && strings.TrimSpace(v) != "" {
		updates["OLCRTC_AUTH_TOKEN"] = strings.TrimSpace(v)
	}
	if v, ok := req["clear_auth_token"].(bool); ok && v {
		updates["OLCRTC_AUTH_TOKEN"] = ""
	}
	if v, ok := req["openflux_key"].(string); ok {
		updates["OLCRTC_OPENFLUX_KEY"] = strings.TrimSpace(v)
	}
	if v, ok := req["clear_openflux_key"].(bool); ok && v {
		updates["OLCRTC_OPENFLUX_KEY"] = ""
	}
	if v, ok := req["openflux_codec"].(string); ok {
		codec := strings.TrimSpace(strings.ToLower(v))
		if codec == "legacy" {
			updates["OLCRTC_OPENFLUX_CODEC"] = "legacy"
			updates["OLCRTC_CODEC"] = "legacy"
		} else {
			updates["OLCRTC_OPENFLUX_CODEC"] = "batched"
			updates["OLCRTC_CODEC"] = "batched"
		}
	}
	if v, ok := req["dns"].(string); ok {
		updates["OLCRTC_DNS"] = v
	}
	if v, ok := req["socks_proxy"].(string); ok {
		updates["OLCRTC_SOCKS_PROXY"] = v
	}
	if v, ok := req["warp_proxy"].(string); ok {
		updates["OLCRTC_WARP_PROXY"] = v
	}
	if v, ok := req["jitsi_bridge_mode"].(string); ok {
		updates["OLCRTC_JITSI_BRIDGE_MODE"] = normalizeJitsiBridgeMode(v)
	}
	if v, ok := req["jitsi_sctp_max_message_size"].(string); ok {
		updates["OLCRTC_JITSI_SCTP_MAX_MESSAGE_SIZE"] = sanitizeUnsignedString(v)
	}
	if v, ok := req["jitsi_sctp_max_message_size"].(float64); ok {
		updates["OLCRTC_JITSI_SCTP_MAX_MESSAGE_SIZE"] = sanitizeUnsignedFloat(v)
	}
	if v, ok := req["traffic_max_payload_size"].(string); ok {
		updates["OLCRTC_TRAFFIC_MAX_PAYLOAD"] = sanitizeUnsignedString(v)
	}
	if v, ok := req["traffic_max_payload_size"].(float64); ok {
		updates["OLCRTC_TRAFFIC_MAX_PAYLOAD"] = sanitizeUnsignedFloat(v)
	}
	if v, ok := req["traffic_min_delay"].(string); ok {
		updates["OLCRTC_TRAFFIC_MIN_DELAY"] = strings.TrimSpace(v)
	}
	if v, ok := req["traffic_max_delay"].(string); ok {
		updates["OLCRTC_TRAFFIC_MAX_DELAY"] = strings.TrimSpace(v)
	}
	if v, ok := req["debug"].(bool); ok {
		if v {
			updates["OLCRTC_DEBUG"] = "1"
		} else {
			updates["OLCRTC_DEBUG"] = ""
		}
	}
	// ponytail: B24 auth via instance env; empty string clears.
	if v, ok := req["b24_cookies"].(string); ok {
		updates["OLCRTC_B24_COOKIES"] = strings.TrimSpace(v)
	}
	if v, ok := req["b24_sessid"].(string); ok {
		updates["OLCRTC_B24_SESSID"] = strings.TrimSpace(v)
	}
	if v, ok := req["b24_chat_id"].(string); ok {
		updates["OLCRTC_B24_CHAT_ID"] = strings.TrimSpace(v)
	}
	addInstanceTuningUpdates(req, updates)
	return updates
}

// addInstanceTuningUpdates handles the numeric VP8/SEI tuning knobs, split out
// of buildInstanceConfigUpdates to keep each function's branch count low.
func addInstanceTuningUpdates(req map[string]any, updates map[string]string) {
	if v, ok := req["vp8_fps"].(string); ok {
		updates["OLCRTC_VP8_FPS"] = sanitizeUnsignedString(v)
	}
	if v, ok := req["vp8_fps"].(float64); ok {
		updates["OLCRTC_VP8_FPS"] = sanitizeUnsignedFloat(v)
	}
	if v, ok := req["vp8_batch"].(string); ok {
		updates["OLCRTC_VP8_BATCH"] = sanitizeUnsignedString(v)
	}
	if v, ok := req["vp8_batch"].(float64); ok {
		updates["OLCRTC_VP8_BATCH"] = sanitizeUnsignedFloat(v)
	}
	if v, ok := req["sei_fps"].(float64); ok {
		updates["OLCRTC_SEI_FPS"] = fmt.Sprintf("%.0f", v)
	}
	if v, ok := req["sei_batch"].(float64); ok {
		updates["OLCRTC_SEI_BATCH"] = fmt.Sprintf("%.0f", v)
	}
	if v, ok := req["sei_frag"].(float64); ok {
		updates["OLCRTC_SEI_FRAG"] = fmt.Sprintf("%.0f", v)
	}
	if v, ok := req["sei_ack_ms"].(float64); ok {
		updates["OLCRTC_SEI_ACK"] = fmt.Sprintf("%.0f", v)
	}
}

func (s *Server) getInstanceURI(w http.ResponseWriter, id int) {
	uri := s.buildURI(id)
	writeJSON(w, http.StatusOK, map[string]string{"uri": uri})
}

func (s *Server) getInstanceQR(w http.ResponseWriter, id int) {
	// Return a QR-oriented URI. Unlike the short copy URI, this may include
	// auth.token so Android can import a complete wbstream profile from one QR.
	uri := s.buildURIForQR(id)
	writeJSON(w, http.StatusOK, map[string]string{"uri": uri})
}

func (s *Server) restartInstance(w http.ResponseWriter, id int) {
	svc := InstanceService(id)
	if err := SystemctlRestart(svc); err != nil {
		http.Error(w, "Failed to restart", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) stopInstance(w http.ResponseWriter, id int) {
	svc := InstanceService(id)
	if err := SystemctlStop(svc); err != nil {
		http.Error(w, "Failed to stop", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) startInstance(w http.ResponseWriter, id int) {
	svc := InstanceService(id)
	if err := SystemctlStart(svc); err != nil {
		http.Error(w, "Failed to start", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) rotateKey(w http.ResponseWriter, id int) {
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return
	}
	keyHex := hex.EncodeToString(key)
	envPath := InstanceEnvPath(s.cfg.ConfigDir, id)
	if err := SetEnvValue(envPath, "OLCRTC_KEY", keyHex); err != nil {
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return
	}
	svc := InstanceService(id)
	_ = SystemctlRestart(svc)
	if inst := s.buildInstance(id); inst.SubscriptionURI != "" {
		_ = s.refreshLinkedSubscriptionInstance(id, inst.SubscriptionURI)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "key": keyHex})
}

func (s *Server) rotateRoom(w http.ResponseWriter, id int) {
	envPath := InstanceEnvPath(s.cfg.ConfigDir, id)

	// For wbstream auto-rotation is no longer possible because WB Stream
	// disabled the room creation API. Refuse and tell the user to create
	// a room manually and update Room ID via the config form.
	vals := ReadInstanceEnv(envPath)
	carrier := vals["OLCRTC_CARRIER"]
	if carrier == "" {
		carrier = vals["OLCRTC_PROVIDER"]
	}
	if carrier == "wbstream" {
		http.Error(w, "wbstream Room ID can no longer be rotated automatically — WB Stream disabled the room creation API. Create a new room at https://stream.wb.ru and paste its ID into the Room ID field manually.", http.StatusBadRequest)
		return
	}

	if err := SetEnvValue(envPath, "OLCRTC_ROOM_ID", ""); err != nil {
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return
	}
	svc := InstanceService(id)
	_ = SystemctlRestart(svc)
	transport := vals["OLCRTC_TRANSPORT"]
	if carrier == "openflux" && isOpenFluxAutoRoomTransport(transport) {
		s.waitOpenFluxAutoRoom(id, envPath, transport, 15*time.Second)
	}
	if inst := s.buildInstance(id); inst.SubscriptionURI != "" {
		_ = s.refreshLinkedSubscriptionInstance(id, inst.SubscriptionURI)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// isBoardsRoom reports whether the instance runs on a Yandex Board, either
// because the transport says so or because the room link is a board link (the
// Admin UI stores "auto" when its transport select is left alone).
func isBoardsRoom(transport, room string) bool {
	switch strings.ToLower(strings.TrimSpace(transport)) {
	case "boards", "board":
		return true
	}
	return strings.Contains(room, "boards.yandex.ru")
}

// openFluxShareKey resolves the encryption key the exit will actually run with,
// so a share link never hands a phone a profile the exit cannot talk to. The
// launcher takes OLCRTC_OPENFLUX_KEY, then OPENFLUX_KEY, and for boards only
// falls back to OLCRTC_KEY - the field the Admin UI writes.
func openFluxShareKey(vals map[string]string, transport, room string) string {
	for _, name := range []string{"OLCRTC_OPENFLUX_KEY", "OPENFLUX_KEY"} {
		if v := strings.TrimSpace(vals[name]); v != "" {
			return v
		}
	}
	if isBoardsRoom(transport, room) {
		return strings.TrimSpace(vals["OLCRTC_KEY"])
	}
	return ""
}

func isOpenFluxAutoRoomTransport(transport string) bool {
	switch strings.ToLower(strings.TrimSpace(transport)) {
	case "cups", "cupsonline", "avito":
		return true
	default:
		return false
	}
}

// openfluxRoomCheckInterval throttles the journal scan buildInstance does for
// cups instances: the exit publishes a new list when it replaces a room the
// relay closed, and the phone has to hear about it, but the UI polls this path
// far more often than a room can change.
const openfluxRoomCheckInterval = 20 * time.Second

var (
	openfluxRoomCheckMu   sync.Mutex
	openfluxRoomCheckedAt = map[int]time.Time{}
	openfluxRoomSynced    = map[int]string{}
)

// openfluxRoomCheckDue reports whether instance id may be scanned now, and
// records the scan so the next callers within the interval skip it.
func openfluxRoomCheckDue(id int) bool {
	openfluxRoomCheckMu.Lock()
	defer openfluxRoomCheckMu.Unlock()
	now := time.Now()
	if at, ok := openfluxRoomCheckedAt[id]; ok && now.Sub(at) < openfluxRoomCheckInterval {
		return false
	}
	openfluxRoomCheckedAt[id] = now
	return true
}

func formatOpenFluxRoomURL(transport, raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if strings.HasPrefix(raw, "http://") || strings.HasPrefix(raw, "https://") {
		return raw
	}
	switch strings.ToLower(strings.TrimSpace(transport)) {
	case "avito":
		return "https://code.avito.ru/?rooms=" + raw
	default:
		return "https://interview.cups.online/live-coding/?rooms=" + raw
	}
}

func extractOpenFluxRoomFromJournal(svc, transport string) string {
	out, err := exec.Command("journalctl", "-u", svc, "-n", "120", "--no-pager", "-o", "cat").Output()
	if err != nil || len(out) == 0 {
		return ""
	}
	lines := strings.Split(string(out), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if idx := strings.Index(line, "[INFO] Active room URL:"); idx >= 0 {
			u := strings.TrimSpace(line[idx+len("[INFO] Active room URL:"):])
			if u != "" {
				return formatOpenFluxRoomURL(transport, u)
			}
		}
		if strings.Contains(line, "=== COPY THIS TO CLIENT ===") && i+1 < len(lines) {
			next := strings.TrimSpace(lines[i+1])
			if next != "" && !strings.HasPrefix(next, "===") {
				return formatOpenFluxRoomURL(transport, next)
			}
		}
	}
	return ""
}

func (s *Server) waitOpenFluxAutoRoom(id int, envPath, transport string, timeout time.Duration) string {
	svc := InstanceService(id)
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		vals := ReadInstanceEnv(envPath)
		room := strings.TrimSpace(vals["OLCRTC_ROOM_ID"])
		if room != "" && room != "auto" {
			formatted := formatOpenFluxRoomURL(transport, room)
			if formatted != room {
				_ = SetEnvValue(envPath, "OLCRTC_ROOM_ID", formatted)
			}
			return formatted
		}
		if detected := extractOpenFluxRoomFromJournal(svc, transport); detected != "" {
			_ = SetEnvValue(envPath, "OLCRTC_ROOM_ID", detected)
			return detected
		}
		time.Sleep(250 * time.Millisecond)
	}
	return ""
}

// rotateClientID generates a new client identifier for the instance and
// restarts the service. The client_id is included in the published URI;
// peers that imported the previous URI must re-import after rotation.
func (s *Server) rotateClientID(w http.ResponseWriter, id int) {
	newID := uuid.NewString()
	envPath := InstanceEnvPath(s.cfg.ConfigDir, id)
	if err := SetEnvValue(envPath, "OLCRTC_CLIENT_ID", newID); err != nil {
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return
	}
	svc := InstanceService(id)
	_ = SystemctlRestart(svc)
	if inst := s.buildInstance(id); inst.SubscriptionURI != "" {
		_ = s.refreshLinkedSubscriptionInstance(id, inst.SubscriptionURI)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "client_id": newID})
}

// ensureClientID lazy-migrates legacy instances that pre-date the
// per-instance client identifier. If OLCRTC_CLIENT_ID is missing or
// empty it generates a fresh UUID, persists it via SetEnvValue and
// returns the new value. Errors are logged and an empty string is
// returned, in which case buildURI will simply omit the client_id query
// parameter.
func (s *Server) ensureClientID(envPath string, current string) string {
	if current != "" {
		return current
	}
	newID := uuid.NewString()
	if err := SetEnvValue(envPath, "OLCRTC_CLIENT_ID", newID); err != nil {
		logger.Errorf("ensureClientID: persist %s: %v", envPath, err)
		return ""
	}
	return newID
}

func normalizeJitsiBridgeMode(v string) string {
	switch strings.TrimSpace(strings.ToLower(v)) {
	case "colibri-ws", "colibri", "ws", "websocket":
		return "colibri-ws"
	case "sctp", "datachannel", "dc":
		return "sctp"
	default:
		return "auto"
	}
}

func effectiveJitsiBridgeMode(v string) string {
	if strings.TrimSpace(v) == "" {
		return "auto"
	}
	return normalizeJitsiBridgeMode(v)
}

func sanitizeUnsignedString(v string) string {
	v = strings.TrimSpace(v)
	if v == "" {
		return ""
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 {
		return ""
	}
	return strconv.Itoa(n)
}

func sanitizeUnsignedFloat(v float64) string {
	if v < 0 {
		return ""
	}
	return fmt.Sprintf("%.0f", v)
}

func sanitizeUnsignedAny(v any) string {
	switch t := v.(type) {
	case string:
		return sanitizeUnsignedString(t)
	case float64:
		return sanitizeUnsignedFloat(t)
	default:
		return ""
	}
}

func (s *Server) buildInstance(id int) Instance {
	envPath := InstanceEnvPath(s.cfg.ConfigDir, id)
	vals := ReadInstanceEnv(envPath)

	carrier := vals["OLCRTC_CARRIER"]
	if carrier == "" {
		carrier = vals["OLCRTC_PROVIDER"]
	}
	transport := vals["OLCRTC_TRANSPORT"]
	if transport == "" {
		transport = "datachannel"
	}
	name := vals["OLCRTC_NAME"]
	if name == "" {
		name = fmt.Sprintf("%s_olcrtc", carrier)
	}

	clientID := s.ensureClientID(envPath, vals["OLCRTC_CLIENT_ID"])
	if carrier == "openflux" && isOpenFluxAutoRoomTransport(transport) {
		curRoom := strings.TrimSpace(vals["OLCRTC_ROOM_ID"])
		if curRoom == "" || curRoom == "auto" {
			if detected := extractOpenFluxRoomFromJournal(InstanceService(id), transport); detected != "" {
				vals["OLCRTC_ROOM_ID"] = detected
				_ = SetEnvValue(envPath, "OLCRTC_ROOM_ID", detected)
				if uri := s.buildURIWith(vals, clientID); uri != "" {
					_ = s.refreshLinkedSubscriptionInstance(id, uri)
				}
			}
		} else if formatted := formatOpenFluxRoomURL(transport, curRoom); formatted != curRoom {
			vals["OLCRTC_ROOM_ID"] = formatted
			_ = SetEnvValue(envPath, "OLCRTC_ROOM_ID", formatted)
		}
		// The exit swaps a room the relay closed for a fresh one itself and
		// publishes the new list ("[INFO] Active room URL"). Until that list
		// reaches the phone's profile, the phone keeps sending into rooms
		// nobody is in and its traffic dies without a single error. Adopt the
		// published list and push it to the subscription, throttled: the check
		// shells out to journalctl and the UI polls this path often.
		if openfluxRoomCheckDue(id) {
			if detected := extractOpenFluxRoomFromJournal(InstanceService(id), transport); detected != "" {
				curEnvRoom := strings.TrimSpace(vals["OLCRTC_ROOM_ID"])
				openfluxRoomCheckMu.Lock()
				alreadySynced := openfluxRoomSynced[id] == detected
				openfluxRoomCheckMu.Unlock()
				if detected != curEnvRoom || !alreadySynced {
					if detected != curEnvRoom {
						vals["OLCRTC_ROOM_ID"] = detected
						_ = SetEnvValue(envPath, "OLCRTC_ROOM_ID", detected)
					} else {
						vals["OLCRTC_ROOM_ID"] = detected
					}
					if uri := s.buildURIWith(vals, clientID); uri != "" {
						if err := s.refreshLinkedSubscriptionInstance(id, uri); err == nil {
							openfluxRoomCheckMu.Lock()
							openfluxRoomSynced[id] = detected
							openfluxRoomCheckMu.Unlock()
							logger.Infof("openflux %s: exit published a new room list on instance %d, subscription refreshed", transport, id)
						}
					}
				}
			}
		}
	}
	authToken := strings.TrimSpace(vals["OLCRTC_AUTH_TOKEN"])
	authExpiresAt, _ := parseJWTExpiry(authToken)
	openfluxKey := strings.TrimSpace(vals["OLCRTC_OPENFLUX_KEY"])
	if openfluxKey == "" {
		openfluxKey = strings.TrimSpace(vals["OPENFLUX_KEY"])
	}
	hasOpenFluxKey := openfluxKey != "" || (carrier == "openflux" && (transport == "boards" || transport == "board") && strings.TrimSpace(vals["OLCRTC_KEY"]) != "")
	openfluxCodec := strings.TrimSpace(vals["OLCRTC_OPENFLUX_CODEC"])
	if openfluxCodec == "" {
		openfluxCodec = strings.TrimSpace(vals["OLCRTC_CODEC"])
	}
	if openfluxCodec == "" {
		openfluxCodec = "batched"
	}

	label := "Доп. #" + strconv.Itoa(id)
	if id == 0 {
		label = "Основной"
	}

	st, _ := SystemctlStatusInfo(InstanceService(id))
	status := "unknown"
	uptime := ""
	if st != nil {
		status = st.State
		uptime = st.Uptime
	}
	usage := readInstanceUsage(id, status == "running" || status == "active")
	history, historySince, historyComplete := s.instanceHistoryFor(id)

	return Instance{
		ID:                      id,
		Label:                   label,
		Carrier:                 carrier,
		Transport:               transport,
		RoomID:                  vals["OLCRTC_ROOM_ID"],
		ClientID:                clientID,
		HasAuthToken:            authToken != "",
		AuthTokenExpiresAt:      authExpiresAt,
		AuthTokenExpired:        authExpiresAt > 0 && time.Now().Unix() >= authExpiresAt,
		HasOpenFluxKey:          hasOpenFluxKey,
		OpenFluxKey:             openfluxKey,
		OpenFluxCodec:           openfluxCodec,
		HasB24Cookies:           strings.TrimSpace(vals["OLCRTC_B24_COOKIES"]) != "",
		B24Sessid:               vals["OLCRTC_B24_SESSID"],
		B24ChatID:               vals["OLCRTC_B24_CHAT_ID"],
		Name:                    name,
		Status:                  status,
		Uptime:                  uptime,
		URI:                     s.buildURIWith(vals, clientID),
		SubscriptionURI:         s.buildURIWith(vals, clientID),
		SocksProxy:              vals["OLCRTC_SOCKS_PROXY"],
		WarpProxy:               vals["OLCRTC_WARP_PROXY"],
		DNS:                     vals["OLCRTC_DNS"],
		Debug:                   vals["OLCRTC_DEBUG"] == "1",
		JitsiBridgeMode:         effectiveJitsiBridgeMode(vals["OLCRTC_JITSI_BRIDGE_MODE"]),
		JitsiSCTPMaxMessageSize: vals["OLCRTC_JITSI_SCTP_MAX_MESSAGE_SIZE"],
		TrafficMaxPayloadSize:   vals["OLCRTC_TRAFFIC_MAX_PAYLOAD"],
		TrafficMinDelay:         vals["OLCRTC_TRAFFIC_MIN_DELAY"],
		TrafficMaxDelay:         vals["OLCRTC_TRAFFIC_MAX_DELAY"],
		VP8FPS:                  vals["OLCRTC_VP8_FPS"],
		VP8Batch:                vals["OLCRTC_VP8_BATCH"],
		ActivePeers:             usage.ActivePeers,
		UsageKnown:              usage.UsageKnown,
		OldestConnectedAt:       usage.OldestConnectedAt,
		UsageUpdatedAt:          usage.UpdatedAt,
		History:                 history,
		HistorySince:            historySince,
		HistoryComplete:         historyComplete,
	}
}

func (s *Server) buildURI(id int) string {
	envPath := InstanceEnvPath(s.cfg.ConfigDir, id)
	vals := ReadInstanceEnv(envPath)
	clientID := s.ensureClientID(envPath, vals["OLCRTC_CLIENT_ID"])
	return s.buildURIWith(vals, clientID)
}

func (s *Server) buildURIForQR(id int) string {
	envPath := InstanceEnvPath(s.cfg.ConfigDir, id)
	vals := ReadInstanceEnv(envPath)
	clientID := s.ensureClientID(envPath, vals["OLCRTC_CLIENT_ID"])
	return s.buildCompactURIWith(vals, clientID)
}

func (s *Server) buildCompactURIWith(vals map[string]string, clientID string) string {
	carrier := vals["OLCRTC_CARRIER"]
	if carrier == "" {
		carrier = vals["OLCRTC_PROVIDER"]
	}
	room := vals["OLCRTC_ROOM_ID"]
	key := vals["OLCRTC_KEY"]
	transport := vals["OLCRTC_TRANSPORT"]
	name := vals["OLCRTC_NAME"]
	if name == "" {
		if carrier == "openflux" {
			if transport == "mailru" || strings.Contains(room, "mail.ru") {
				name = "OpenFlux Mail.ru"
			} else if transport == "avito" || strings.Contains(room, "avito.ru") {
				name = "OpenFlux Avito"
			} else if transport == "cups" || transport == "cupsonline" || strings.Contains(room, "cups.online") {
				name = "OpenFlux Cups"
			} else if transport == "telemost" || strings.Contains(room, "telemost.yandex.ru") {
				name = "OpenFlux Telemost"
			} else if transport == "bitrix24" || transport == "bitrix" || strings.Contains(room, "bitrix24") {
				name = "OpenFlux Bitrix24"
			} else if transport == "vyandex" {
				name = "OpenFlux Volga"
			} else if isBoardsRoom(transport, room) {
				name = "OpenFlux Boards"
			} else {
				name = "OpenFlux Yandex"
			}
		} else {
			name = fmt.Sprintf("%s_olcrtc", carrier)
		}
	}

	if carrier == "openflux" {
		host := "yandex"
		if transport == "mailru" || strings.Contains(room, "mail.ru") {
			host = "mailru"
		} else if transport == "avito" || strings.Contains(room, "avito.ru") {
			host = "avito"
		} else if transport == "cups" || transport == "cupsonline" || strings.Contains(room, "cups.online") {
			host = "cups"
		} else if transport == "telemost" || strings.Contains(room, "telemost.yandex.ru") {
			host = "telemost"
		} else if transport == "bitrix24" || transport == "bitrix" || strings.Contains(room, "bitrix24") {
			host = "bitrix24"
		} else if transport == "vyandex" {
			host = "vyandex"
		} else if isBoardsRoom(transport, room) {
			host = "boards"
		}
		uri := fmt.Sprintf("openflux://%s?url=%s", host, url.QueryEscape(room))
		if transport != "" && transport != "auto" {
			uri += "&t=" + url.QueryEscape(transport)
		}
		if dns := strings.TrimSpace(vals["OLCRTC_DNS"]); dns != "" && dns != "77.88.8.8:53" {
			uri += "&d=" + url.QueryEscape(dns)
		}
		if encKey := openFluxShareKey(vals, transport, room); encKey != "" {
			uri += "&k=" + url.QueryEscape(encKey)
		}
		codec := strings.TrimSpace(vals["OLCRTC_OPENFLUX_CODEC"])
		if codec == "" {
			codec = strings.TrimSpace(vals["OLCRTC_CODEC"])
		}
		if codec != "" && codec != "batched" {
			uri += "&c=" + url.QueryEscape(codec)
		}
		uri += "#" + url.QueryEscape(name)
		return uri
	}

	vp8Fps := vals["OLCRTC_VP8_FPS"]
	vp8Batch := vals["OLCRTC_VP8_BATCH"]

	uri := fmt.Sprintf("olconnect://%s@r/%s?k=%s", carrier, url.PathEscape(room), url.QueryEscape(key))
	if transport != "" && transport != "datachannel" {
		uri += "&t=" + url.QueryEscape(transport)
		if transport == "vp8channel" {
			if vp8Fps != "" && vp8Fps != "60" {
				uri += "&f=" + url.QueryEscape(vp8Fps)
			}
			if vp8Batch != "" && vp8Batch != "8" {
				uri += "&b=" + url.QueryEscape(vp8Batch)
			}
		}
	}
	uri += "&core=legacy"
	if clientID != "" {
		uri += "&c=" + url.QueryEscape(clientID)
	}
	if dns := strings.TrimSpace(vals["OLCRTC_DNS"]); dns != "" && dns != "77.88.8.8:53" {
		uri += "&d=" + url.QueryEscape(dns)
	}
	uri += "#" + url.QueryEscape(name)
	return uri
}

// buildURIWith renders the deep-link URI from a pre-loaded env map. It is
// extracted so buildInstance does not have to read the env file twice.
func (s *Server) buildURIWith(vals map[string]string, clientID string) string {
	carrier := vals["OLCRTC_CARRIER"]
	if carrier == "" {
		carrier = vals["OLCRTC_PROVIDER"]
	}
	room := vals["OLCRTC_ROOM_ID"]
	key := vals["OLCRTC_KEY"]
	transport := vals["OLCRTC_TRANSPORT"]
	name := vals["OLCRTC_NAME"]
	if name == "" {
		if carrier == "openflux" {
			if transport == "mailru" || strings.Contains(room, "mail.ru") {
				name = "OpenFlux Mail.ru"
			} else if transport == "avito" || strings.Contains(room, "avito.ru") {
				name = "OpenFlux Avito"
			} else if transport == "cups" || transport == "cupsonline" || strings.Contains(room, "cups.online") {
				name = "OpenFlux Cups"
			} else if transport == "telemost" || strings.Contains(room, "telemost.yandex.ru") {
				name = "OpenFlux Telemost"
			} else if transport == "bitrix24" || transport == "bitrix" || strings.Contains(room, "bitrix24") {
				name = "OpenFlux Bitrix24"
			} else if transport == "vyandex" {
				name = "OpenFlux Volga"
			} else if isBoardsRoom(transport, room) {
				name = "OpenFlux Boards"
			} else {
				name = "OpenFlux Yandex"
			}
		} else {
			name = fmt.Sprintf("%s_olcrtc", carrier)
		}
	}

	if carrier == "openflux" {
		host := "yandex"
		if transport == "mailru" || strings.Contains(room, "mail.ru") {
			host = "mailru"
		} else if transport == "avito" || strings.Contains(room, "avito.ru") {
			host = "avito"
		} else if transport == "cups" || transport == "cupsonline" || strings.Contains(room, "cups.online") {
			host = "cups"
		} else if transport == "telemost" || strings.Contains(room, "telemost.yandex.ru") {
			host = "telemost"
		} else if transport == "bitrix24" || transport == "bitrix" || strings.Contains(room, "bitrix24") {
			host = "bitrix24"
		} else if transport == "vyandex" {
			host = "vyandex"
		} else if isBoardsRoom(transport, room) {
			host = "boards"
		}
		uri := fmt.Sprintf("openflux://%s?url=%s", host, url.QueryEscape(room))
		if transport != "" && transport != "auto" {
			uri += "&t=" + url.QueryEscape(transport)
		}
		if dns := strings.TrimSpace(vals["OLCRTC_DNS"]); dns != "" && dns != "77.88.8.8:53" {
			uri += "&d=" + url.QueryEscape(dns)
		}
		if encKey := openFluxShareKey(vals, transport, room); encKey != "" {
			uri += "&k=" + url.QueryEscape(encKey)
		}
		codec := strings.TrimSpace(vals["OLCRTC_OPENFLUX_CODEC"])
		if codec == "" {
			codec = strings.TrimSpace(vals["OLCRTC_CODEC"])
		}
		if codec != "" && codec != "batched" {
			uri += "&c=" + url.QueryEscape(codec)
		}
		uri += "#" + url.QueryEscape(name)
		return uri
	}

	vp8Fps := vals["OLCRTC_VP8_FPS"]
	vp8Batch := vals["OLCRTC_VP8_BATCH"]

	uri := fmt.Sprintf("olconnect://%s@room/%s?key=%s", carrier, url.PathEscape(room), url.QueryEscape(key))
	if transport != "" && transport != "datachannel" {
		uri += "&transport=" + url.QueryEscape(transport)
		if transport == "vp8channel" {
			if vp8Fps != "" {
				uri += "&vp8_fps=" + url.QueryEscape(vp8Fps)
			}
			if vp8Batch != "" {
				uri += "&vp8_batch=" + url.QueryEscape(vp8Batch)
			}
		}
	}
	uri += "&core=legacy"
	if clientID != "" {
		uri += "&client_id=" + url.QueryEscape(clientID)
	}
	if dns := strings.TrimSpace(vals["OLCRTC_DNS"]); dns != "" && dns != "77.88.8.8:53" {
		uri += "&dns=" + url.QueryEscape(dns)
	}
	uri += "#" + url.QueryEscape(name)
	return uri
}

func (s *Server) pingInstance(w http.ResponseWriter, id int) {
	st, err := SystemctlStatusInfo(InstanceService(id))
	if err != nil {
		logger.Errorf("ping instance %d: %v", id, err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{
			"error":   "failed_to_check_status",
			"message": err.Error(),
		})
		return
	}
	instanceStatus := "unknown"
	if st != nil {
		instanceStatus = st.State
	}

	envPath := InstanceEnvPath(s.cfg.ConfigDir, id)
	vals := ReadInstanceEnv(envPath)

	target, kind := pickPingTarget(vals)

	rtt, loss, err := runPing(target)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":              false,
			"instance_status": instanceStatus,
			"target":          target,
			"target_kind":     kind,
			"message":         "Не удалось пинговать " + target + ": " + err.Error(),
		})
		return
	}

	ok := loss < 100 && instanceStatus == "running"
	msg := fmt.Sprintf("%s · %.1f ms · потери %d%%", target, rtt, loss)
	if instanceStatus != "running" {
		msg = "Инстанс не запущен (" + instanceStatus + "). Цель: " + msg
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":              ok,
		"instance_status": instanceStatus,
		"target":          target,
		"target_kind":     kind,
		"rtt_ms":          rtt,
		"packet_loss":     loss,
		"message":         msg,
	})
}

// pickPingTarget chooses what to ping for an instance:
//  1. Host of OLCRTC_SOCKS_PROXY (the actual upstream the instance routes through)
//  2. Host of OLCRTC_WARP_PROXY
//  3. 1.1.1.1 as a generic internet-reachability probe
func pickPingTarget(vals map[string]string) (host, kind string) {
	if v := strings.TrimSpace(vals["OLCRTC_SOCKS_PROXY"]); v != "" {
		if h := extractHost(v); h != "" {
			return h, "socks_proxy"
		}
	}
	if v := strings.TrimSpace(vals["OLCRTC_WARP_PROXY"]); v != "" {
		if h := extractHost(v); h != "" {
			return h, "warp_proxy"
		}
	}
	return "1.1.1.1", "internet"
}

// extractHost pulls the host portion out of either a URL ("scheme://[user:pass@]host:port")
// or a plain "host:port" / "host" string.
func extractHost(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	if strings.Contains(s, "://") {
		if u, err := url.Parse(s); err == nil && u.Host != "" {
			if h, _, err := net.SplitHostPort(u.Host); err == nil {
				return h
			}
			return u.Host
		}
	}
	if h, _, err := net.SplitHostPort(s); err == nil {
		return h
	}
	return s
}

var pingAvgRTT = regexp.MustCompile(`(?:rtt|round-trip)\s+min/avg/max(?:/m?dev)?\s*=\s*[\d.]+/([\d.]+)/`)
var pingLoss = regexp.MustCompile(`(\d+)% packet loss`)

// runPing shells out to `ping -c 3 -W 2 <host>` and returns the average RTT
// (ms) and packet loss percentage.
func runPing(host string) (avgMs float64, lossPct int, err error) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "ping", "-c", "3", "-W", "2", host)
	out, err := cmd.CombinedOutput()
	output := string(out)
	// ping returns non-zero on 100% loss but still prints stats — parse before
	// surfacing the error.
	lossPct = 100
	if m := pingLoss.FindStringSubmatch(output); len(m) == 2 {
		if n, perr := strconv.Atoi(m[1]); perr == nil {
			lossPct = n
		}
	}
	if m := pingAvgRTT.FindStringSubmatch(output); len(m) == 2 {
		if v, perr := strconv.ParseFloat(m[1], 64); perr == nil {
			avgMs = v
		}
	}
	if lossPct < 100 {
		return avgMs, lossPct, nil
	}
	if err == nil {
		err = fmt.Errorf("100%% packet loss")
	} else if ctx.Err() == context.DeadlineExceeded {
		err = fmt.Errorf("таймаут")
	}
	return avgMs, lossPct, err
}
