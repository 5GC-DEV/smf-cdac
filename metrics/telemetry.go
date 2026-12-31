// SPDX-FileCopyrightText: 2021 Open Networking Foundation <info@opennetworking.org>
//
// SPDX-License-Identifier: Apache-2.0

/*
* Handles statistics for SMF
*
 */

package metrics

import (
	"net/http"
	"sync"
	"time"

	"github.com/omec-project/smf/logger"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

const (
	labelDirection = "direction"
	labelDnn       = "dnn"
)

// SmfStats captures SMF level stats
type SmfStats struct {
	n11Msg             *prometheus.CounterVec
	n4Msg              *prometheus.CounterVec
	svcNrfMsg          *prometheus.CounterVec
	svcPcfMsg          *prometheus.CounterVec
	svcUdmMsg          *prometheus.CounterVec
	sessions           *prometheus.GaugeVec
	sessProfile        *prometheus.GaugeVec
	sessStats          *prometheus.CounterVec
	sessRequest        *prometheus.CounterVec
	sessRelease        *prometheus.CounterVec
	sessFailure        *prometheus.CounterVec
	resSetupFailure    *prometheus.CounterVec
	ue_session_ip_info *prometheus.GaugeVec
	coreSubscriber     *prometheus.GaugeVec
	nfStatus           *prometheus.GaugeVec
	smfSvcStats        *prometheus.CounterVec
	sessionsTotal      *prometheus.GaugeVec

	// upfRestoration counts what happened to each session after a UPF restarted, and
	// upfUnrestored is how many of that UPF's sessions are currently not carrying traffic.
	//
	// These exist because the failure they describe is silent by construction. Before this,
	// every signal an operator could read reported health after a UPF restart: the association
	// reached its established state, heartbeats continued, and no error was logged, while every
	// session on that UPF forwarded nothing. A restoration that partially succeeds reproduces
	// exactly that ambiguity unless its outcome is counted.
	//
	// Labelled by UPF, never by subscriber. A per-session label here would put a SUPI in a
	// metrics endpoint.
	upfRestoration *prometheus.CounterVec
	upfUnrestored  *prometheus.GaugeVec

	nasTimer   *prometheus.CounterVec
	modAbandon *prometheus.CounterVec
}

var smfStats *SmfStats

// liveSubscriber stores the current labels for one SM context. Using the SM
// context reference as the key keeps multiple PDU sessions for one SUPI distinct.
type liveSubscriber struct {
	imsi, ip, state, smfIP, dnn, slice, upf string
}

type sessionGroup struct {
	smfIP, slice, dnn, upf string
}

var (
	liveSubscriberMu  sync.Mutex
	liveSubscribers   = make(map[string]liveSubscriber)
	liveSessionGroups = make(map[sessionGroup]float64)
)

// msgCounterLabels is the shared label set for the per-interface message counters below.
var msgCounterLabels = []string{"smf_id", "msg_type", labelDirection, "result", "reason"}

// labelUpf is the user-plane label shared by the counters below.
const labelUpf = "upf"

func initSmfStats() *SmfStats {
	return &SmfStats{
		n11Msg: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "n11_messages_total",
			Help: "N11 interface counters",
		}, msgCounterLabels),

		n4Msg: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "n4_messages_total",
			Help: "N4 interface counters",
		}, msgCounterLabels),

		svcNrfMsg: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "nrf_messages_total",
			Help: "NRF service counters",
		}, msgCounterLabels),

		svcPcfMsg: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "pcf_messages_total",
			Help: "PCF service counters",
		}, msgCounterLabels),

		svcUdmMsg: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "udm_messages_total",
			Help: "UDM service counters",
		}, msgCounterLabels),

		sessions: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "smf_pdu_sessions",
			Help: "Number of SMF PDU sessions grouped by SMF, slice, DNN and UPF",
		}, []string{"smf_ip", "slice", labelDnn, "upf"}),

		sessionsTotal: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "smf_pdu_sessions_total",
			Help: "Total number of SM contexts currently in the SMF, by instance",
		}, []string{"node_id"}),

		coreSubscriber: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "core_subscriber",
			Help: "Current SMF subscriber and PDU-session details",
		}, []string{"imsi", "ip_addr", "state", "smf_ip", labelDnn, "slice", "upf"}),

		nfStatus: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "nf_status",
			Help: "Network function status (1=connected, 0=disconnected)",
		}, []string{"Nfname", "nfType"}),

		smfSvcStats: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "smf_svc_stats",
			Help: "SMF service message counters",
		}, []string{"smfid", "msgtype"}),

		sessProfile: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "smf_pdu_session_profile",
			Help: "SMF PDU session Profile",
		}, []string{"id", "ip", "state", "upf", "enterprise"}),

		sessStats: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "smf_pdu_session_stats",
			Help: "Counter of total session status",
		}, []string{"msg_type", "result"}),

		sessRequest: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "smf_pdu_session_requests",
			Help: "Counter of total pdu session requests",
		}, []string{"smf_id", "msg_type", "result"}),

		sessRelease: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "smf_pdu_session_release",
			Help: "Number of SMF PDU sessions release",
		}, []string{"msg_type", labelDirection, "result"}),

		sessFailure: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "smf_pdu_session_failures",
			Help: "counter of SMF PDU session establishment failure",
		}, []string{"smf_id", "msg_type", labelDirection, "result"}),

		resSetupFailure: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "smf_resource_setup_failures",
			Help: "counter of SMF PDU session resource setup failure",
		}, []string{"smf_id", "supi", "pdu_session_id", labelDnn}),

		ue_session_ip_info: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "ue_supi_ip_info",
			Help: "Mapping of UE SUPI (IMSI) to allocated IP address",
		}, []string{"ueid", "ueip"}),

		upfRestoration: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "smf_upf_restoration_sessions_total",
			Help: "Sessions handled after a UPF restart, by outcome",
		}, []string{"id", labelUpf, "outcome"}),

		upfUnrestored: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "smf_upf_unrestored_sessions",
			Help: "Sessions on a UPF that are not carrying traffic after a restart",
		}, []string{"id", labelUpf}),

		modAbandon: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "smf_pdu_session_modification_abandoned_total",
			Help: "PDU session modifications the network could not apply, by where it gave up and why",
		}, []string{"path", "cause"}),

		nasTimer: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "smf_nas_timer_resolution_total",
			Help: "NAS timer values applied to new sessions, by the layer that decided them",
		}, []string{"timer", "source", "value"}),
	}
}

func (ps *SmfStats) register() error {
	if err := prometheus.Register(ps.n11Msg); err != nil {
		return err
	}
	if err := prometheus.Register(ps.n4Msg); err != nil {
		return err
	}
	if err := prometheus.Register(ps.svcNrfMsg); err != nil {
		return err
	}
	if err := prometheus.Register(ps.svcPcfMsg); err != nil {
		return err
	}
	if err := prometheus.Register(ps.svcUdmMsg); err != nil {
		return err
	}
	if err := prometheus.Register(ps.sessions); err != nil {
		return err
	}
	if err := prometheus.Register(ps.sessionsTotal); err != nil {
		return err
	}
	if err := prometheus.Register(ps.coreSubscriber); err != nil {
		return err
	}
	if err := prometheus.Register(ps.nfStatus); err != nil {
		return err
	}
	if err := prometheus.Register(ps.smfSvcStats); err != nil {
		return err
	}
	if err := prometheus.Register(ps.sessProfile); err != nil {
		return err
	}
	if err := prometheus.Register(ps.sessStats); err != nil {
		return err
	}
	if err := prometheus.Register(ps.sessRequest); err != nil {
		return err
	}
	if err := prometheus.Register(ps.sessRelease); err != nil {
		return err
	}
	if err := prometheus.Register(ps.sessFailure); err != nil {
		return err
	}
	if err := prometheus.Register(ps.resSetupFailure); err != nil {
		return err
	}
	if err := prometheus.Register(ps.ue_session_ip_info); err != nil {
		return err
	}
	if err := prometheus.Register(ps.upfRestoration); err != nil {
		return err
	}
	if err := prometheus.Register(ps.upfUnrestored); err != nil {
		return err
	}
	if err := prometheus.Register(ps.nasTimer); err != nil {
		return err
	}
	if err := prometheus.Register(ps.modAbandon); err != nil {
		return err
	}
	return nil
}

func init() {
	smfStats = initSmfStats()

	if err := smfStats.register(); err != nil {
		logger.InitLog.Panicln("SMF Stats register failed")
	}
}

// InitMetrics initialises SMF stats
func InitMetrics() {
	// Dedicated mux: never serve http.DefaultServeMux, which other imports may populate.
	mux := http.NewServeMux()
	mux.Handle("/metrics", promhttp.Handler())
	srv := &http.Server{
		Addr:              ":9089",
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	if err := srv.ListenAndServe(); err != nil {
		logger.InitLog.Fatalf("failed to start metrics server: %v", err)
	}
}

// IncrementN11MsgStats increments message level stats
func IncrementN11MsgStats(smfID, msgType, direction, result, reason string) {
	smfStats.n11Msg.WithLabelValues(smfID, msgType, direction, result, reason).Inc()
}

// IncrementN4MsgStats increments message level stats
func IncrementN4MsgStats(smfID, msgType, direction, result, reason string) {
	smfStats.n4Msg.WithLabelValues(smfID, msgType, direction, result, reason).Inc()
}

// IncrementSvcNrfMsgStats increments message level stats
func IncrementSvcNrfMsgStats(smfID, msgType, direction, result, reason string) {
	smfStats.svcNrfMsg.WithLabelValues(smfID, msgType, direction, result, reason).Inc()
}

// IncrementSvcPcfMsgStats increments message level stats
func IncrementSvcPcfMsgStats(smfID, msgType, direction, result, reason string) {
	smfStats.svcPcfMsg.WithLabelValues(smfID, msgType, direction, result, reason).Inc()
}

// IncrementSvcUdmMsgStats increments message level stats
func IncrementSvcUdmMsgStats(smfID, msgType, direction, result, reason string) {
	smfStats.svcUdmMsg.WithLabelValues(smfID, msgType, direction, result, reason).Inc()
}

// SetSessStats maintains Session level stats
func SetSessStats(nodeId string, count uint64) {
	smfStats.sessionsTotal.WithLabelValues(nodeId).Set(float64(count))
}

// UpdateLiveSubscriber maintains the SMF-owned live subscriber series and the
// grouped PDU-session count formerly maintained by metricfunc.
func UpdateLiveSubscriber(contextKey, imsi, ip, state, smfIP, dnn, slice, upf string, remove bool) {
	if contextKey == "" {
		contextKey = imsi
	}
	if contextKey == "" {
		return
	}

	current := liveSubscriber{imsi: imsi, ip: ip, state: state, smfIP: smfIP, dnn: dnn, slice: slice, upf: upf}
	currentGroup := sessionGroup{smfIP: smfIP, slice: slice, dnn: dnn, upf: upf}

	liveSubscriberMu.Lock()
	defer liveSubscriberMu.Unlock()

	previous, exists := liveSubscribers[contextKey]
	if exists {
		smfStats.coreSubscriber.DeleteLabelValues(previous.imsi, previous.ip, previous.state, previous.smfIP, previous.dnn, previous.slice, previous.upf)
	}

	if remove {
		if exists {
			decrementSessionGroup(sessionGroup{smfIP: previous.smfIP, slice: previous.slice, dnn: previous.dnn, upf: previous.upf})
			delete(liveSubscribers, contextKey)
		}
		return
	}

	if !exists {
		liveSessionGroups[currentGroup]++
	} else {
		previousGroup := sessionGroup{smfIP: previous.smfIP, slice: previous.slice, dnn: previous.dnn, upf: previous.upf}
		if previousGroup != currentGroup {
			decrementSessionGroup(previousGroup)
			liveSessionGroups[currentGroup]++
		}
	}
	liveSubscribers[contextKey] = current
	smfStats.coreSubscriber.WithLabelValues(imsi, ip, state, smfIP, dnn, slice, upf).Set(1)
	smfStats.sessions.WithLabelValues(smfIP, slice, dnn, upf).Set(liveSessionGroups[currentGroup])
}

func decrementSessionGroup(group sessionGroup) {
	count := liveSessionGroups[group] - 1
	if count <= 0 {
		delete(liveSessionGroups, group)
		// Keep the label series at zero so the SMO can distinguish an empty
		// group from a metric that has never been observed.
		smfStats.sessions.WithLabelValues(group.smfIP, group.slice, group.dnn, group.upf).Set(0)
		return
	}
	liveSessionGroups[group] = count
	smfStats.sessions.WithLabelValues(group.smfIP, group.slice, group.dnn, group.upf).Set(count)
}

// SetNfStatus exposes UPF association state directly from the SMF metrics endpoint.
func SetNfStatus(nfName, nfType string, connected bool) {
	value := 0.0
	if connected {
		value = 1
	}
	smfStats.nfStatus.WithLabelValues(nfName, nfType).Set(value)
}

// IncrementSmfSvcStats exposes service-message counters directly from SMF.
func IncrementSmfSvcStats(smfID, msgType string) {
	smfStats.smfSvcStats.WithLabelValues(smfID, msgType).Inc()
}

// SetSessProfileStats maintains Session profile info
func SetSessProfileStats(id, ip, state, upf, enterprise string, count uint64) {
	smfStats.sessProfile.WithLabelValues(id, ip, state, upf, enterprise).Set(float64(count))
}

// IncrementNoOfSessions increments session level stats
func IncrementNoOfSessions(msgType, result string) {
	smfStats.sessStats.WithLabelValues(msgType, result).Inc()
}

// IncrementNoOfSessReq increments pdu session requests stats
func IncrementNoOfSessReq(smfID, msgType, result string) {
	smfStats.sessRequest.WithLabelValues(smfID, msgType, result).Inc()
}

// IncrementSessReleaseStats increments session release stats
func IncrementSessReleaseStats(msgType, direction, result string) {
	smfStats.sessRelease.WithLabelValues(msgType, direction, result).Inc()
}

// IncrementSessFailureStats increments session failure stats
func IncrementSessFailureStats(smfID, msgType, direction, result string) {
	smfStats.sessFailure.WithLabelValues(smfID, msgType, direction, result).Inc()
}

// IncrementResSetupFailureStats increments resource setup failure stats
func IncrementResSetupFailureStats(smfID, supi, pduSessionId, dnn string) {
	smfStats.resSetupFailure.WithLabelValues(smfID, supi, pduSessionId, dnn).Inc()
}

func SetUESessionIP(ueid, ueip string) {
	smfStats.ue_session_ip_info.WithLabelValues(ueid, ueip).Set(1)
}

func DeleteUESessionIP(ueid, ueip string) {
	smfStats.ue_session_ip_info.DeleteLabelValues(ueid, ueip)
}

// DeleteSessProfileStats removes the session profile series published when the session went
// active, using the exact labels it was set with. Setting a fresh 0-valued series instead (with
// upf/enterprise re-derived at a later point in time) would leave the original active series
// behind forever, showing the same session twice.
func DeleteSessProfileStats(id, ip, state, upf, enterprise string) {
	smfStats.sessProfile.DeleteLabelValues(id, ip, state, upf, enterprise)
}

// AddUpfRestorationStats records the outcome for sessions handled after a UPF restart. The counts
// are kept apart on purpose: a restoration that restored some sessions and released the rest must
// not be reportable as simply having completed.
//
// The outcome is one of six, and a dashboard should expect all of them:
//
//	restored                  - re-installed on the node and carrying traffic again
//	released                  - torn down because the node would not accept it back
//	skipped                   - not attempted: busy, purged, or no longer live
//	unexaminable              - nothing could be learned about it, so it is not known to be healthy
//	gone                      - no longer anchored on this node when the wave reached it
//	releasedRestoredFromStore - read back from the datastore after this SMF started, and torn down
//	                            rather than re-installed
func AddUpfRestorationStats(smfID, upf, outcome string, count int) {
	if count <= 0 {
		return
	}
	smfStats.upfRestoration.WithLabelValues(smfID, upf, outcome).Add(float64(count))
}

// SetUpfUnrestoredSessions records how many of a UPF's sessions are not carrying traffic. It is set
// to zero on a restoration that leaves none behind, so a UPF that has recovered stops reporting a
// backlog it no longer has.
func SetUpfUnrestoredSessions(smfID, upf string, count int) {
	smfStats.upfUnrestored.WithLabelValues(smfID, upf).Set(float64(count))
}

// IncrementNasTimerStats records the value applied to a new session and the layer that decided
// it. The source is the part worth alerting on: a deployment silently running the terrestrial
// value over a satellite link looks exactly like one whose UEs stopped answering.
func IncrementNasTimerStats(timer, source, value string) {
	smfStats.nasTimer.WithLabelValues(timer, source, value).Inc()
}

// IncrementModificationAbandonedStats records a modification the network gave up on. The
// subscriber identity is deliberately not a label — it is unbounded cardinality and it
// identifies a person; the accompanying log carries it for the sessions that need chasing.
func IncrementModificationAbandonedStats(path, cause string) {
	smfStats.modAbandon.WithLabelValues(path, cause).Inc()
}
