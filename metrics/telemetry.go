// SPDX-FileCopyrightText: 2021 Open Networking Foundation <info@opennetworking.org>
//
// SPDX-License-Identifier: Apache-2.0

/*
* Handles statistics for SMF
*
 */

package metrics

import (
	"net"
	"net/http"
	"sync"

	"github.com/omec-project/smf/logger"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// SmfStats captures SMF level stats
type SmfStats struct {
	sessionGroups        *prometheus.GaugeVec
	coreSubscriber       *prometheus.GaugeVec
	nfStatus             *prometheus.GaugeVec
	smfSvcStats          *prometheus.CounterVec
	n11Msg               *prometheus.CounterVec
	n11MsgTotal          prometheus.Counter
	n4Msg                *prometheus.CounterVec
	n4MsgTotal           prometheus.Counter
	svcNrfMsg            *prometheus.CounterVec
	svcNrfMsgTotal       prometheus.Counter
	svcPcfMsg            *prometheus.CounterVec
	svcPcfMsgTotal       prometheus.Counter
	svcUdmMsg            *prometheus.CounterVec
	svcUdmMsgTotal       prometheus.Counter
	sessions             *prometheus.GaugeVec
	sessProfile          *prometheus.GaugeVec
	sessStats            *prometheus.CounterVec
	sessStatsTotal       prometheus.Counter
	sessRequest          *prometheus.CounterVec
	sessRequestTotal     prometheus.Counter
	sessRelease          *prometheus.CounterVec
	sessReleaseTotal     prometheus.Counter
	sessFailure          *prometheus.CounterVec
	sessFailureTotal     prometheus.Counter
	resSetupFailure      *prometheus.CounterVec
	resSetupFailureTotal prometheus.Counter
	ue_session_ip_info   *prometheus.GaugeVec
}

var smfStats *SmfStats

// liveSubscriber tracks each PDU session separately, even when several share a SUPI.
type liveSubscriber struct {
	imsi, ip, state, smfIP, dnn, slice, upf, upfAddr string
}

type sessionGroup struct {
	smfIP, slice, dnn, upf string
}

var (
	liveSubscriberMu  sync.Mutex
	liveSubscribers   = make(map[string]liveSubscriber)
	liveSessionGroups = make(map[sessionGroup]float64)
)

func initSmfStats() *SmfStats {
	return &SmfStats{
		// SMO uses the detailed series for breakdowns and smf_*_total for dashboard totals.
		n11Msg: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "n11_messages",
			Help: "N11 interface counters",
		}, []string{"smf_id", "msg_type", "direction", "result", "reason"}),

		n4Msg: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "n4_messages",
			Help: "N4 interface counters",
		}, []string{"smf_id", "msg_type", "direction", "result", "reason"}),

		svcNrfMsg: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "nrf_messages",
			Help: "NRF service counters",
		}, []string{"smf_id", "msg_type", "direction", "result", "reason"}),

		svcPcfMsg: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "pcf_messages",
			Help: "PCF service counters",
		}, []string{"smf_id", "msg_type", "direction", "result", "reason"}),

		svcUdmMsg: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "udm_messages",
			Help: "UDM service counters",
		}, []string{"smf_id", "msg_type", "direction", "result", "reason"}),

		sessions: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "smf_pdu_sessions",
			Help: "Number of SMF PDU sessions grouped by SMF, slice, DNN and UPF",
		}, []string{"smf_ip", "slice", "dnn", "upf"}),

		sessionsTotal: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "smf_pdu_sessions_total",
			Help: "Total number of SM contexts currently in the SMF, by instance",
		}, []string{"node_id"}),

		// Keep grouped counts separate so summing the SMO gauge never counts sessions twice.
		sessionGroups: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "smf_pdu_sessions_by_group",
			Help: "Number of SMF PDU sessions grouped by SMF, slice, DNN and UPF",
		}, []string{"smf_ip", "slice", "dnn", "upf"}),

		coreSubscriber: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "core_subscriber",
			Help: "Current SMF subscriber and PDU-session details",
		}, []string{"imsi", "ip_addr", "state", "smf_ip", "dnn", "slice", "upf", "upf_addr", "sm_context_ref"}),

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
			Help: "Counter of total session creations",
		}, []string{"msg_type", "result"}),

		sessRequest: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "smf_pdu_session_requests",
			Help: "Counter of total pdu session requests",
		}, []string{"smf_id", "msg_type", "result"}),

		sessRelease: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "smf_pdu_session_release",
			Help: "Number of SMF PDU sessions release",
		}, []string{"msg_type", "direction", "result"}),

		sessFailure: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "smf_pdu_session_failures",
			Help: "counter of SMF PDU session establishment failure",
		}, []string{"smf_id", "msg_type", "direction", "result"}),

		resSetupFailure: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "smf_resource_setup_failures",
			Help: "counter of SMF PDU session resource setup failure",
		}, []string{"smf_id", "supi", "pdu_session_id", "dnn"}),

		ue_session_ip_info: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "ue_supi_ip_info",
			Help: "Mapping of UE SUPI (IMSI) to allocated IP address",
		}, []string{"ueid", "ueip"}),

		sessRequestTotal: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "smf_pdu_session_requested_total",
			Help: "Total count of session requests",
		}),

		sessStatsTotal: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "smf_pdu_session_created_total",
			Help: "Total count of session creations",
		}),

		sessFailureTotal: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "smf_pdu_session_failed_total",
			Help: "Total count of session failures",
		}),

		sessReleaseTotal: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "smf_pdu_session_released_total",
			Help: "Total count of session releases",
		}),

		resSetupFailureTotal: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "smf_resource_setup_failed_total",
			Help: "Total count of SMF PDU session resource setup failures",
		}),

		n11MsgTotal: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "smf_n11_messages_total",
			Help: "Total N11 interface counters",
		}),

		svcNrfMsgTotal: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "smf_nrf_messages_total",
			Help: "Total NRF service counters",
		}),

		svcPcfMsgTotal: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "smf_pcf_messages_total",
			Help: "Total PCF service counters",
		}),

		svcUdmMsgTotal: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "smf_udm_messages_total",
			Help: "Total UDM service counters",
		}),

		n4MsgTotal: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "smf_n4_messages_total",
			Help: "Total N4 interface counters",
		}),
	}
}

func (ps *SmfStats) register() error {
	if err := prometheus.Register(ps.sessionGroups); err != nil {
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
	if err := prometheus.Register(ps.sessRequestTotal); err != nil {
		return err
	}
	if err := prometheus.Register(ps.sessStatsTotal); err != nil {
		return err
	}
	if err := prometheus.Register(ps.sessFailureTotal); err != nil {
		return err
	}
	if err := prometheus.Register(ps.sessReleaseTotal); err != nil {
		return err
	}
	if err := prometheus.Register(ps.resSetupFailureTotal); err != nil {
		return err
	}
	if err := prometheus.Register(ps.n11MsgTotal); err != nil {
		return err
	}
	if err := prometheus.Register(ps.svcNrfMsgTotal); err != nil {
		return err
	}
	if err := prometheus.Register(ps.svcPcfMsgTotal); err != nil {
		return err
	}
	if err := prometheus.Register(ps.svcUdmMsgTotal); err != nil {
		return err
	}
	if err := prometheus.Register(ps.n4MsgTotal); err != nil {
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

// Keep the metrics endpoint independent of the profiling server.
func metricsHandler() http.Handler {
	mux := http.NewServeMux()
	mux.Handle("/metrics", promhttp.Handler())
	return mux
}

// InitMetrics initialises SMF stats
func InitMetrics() {
	listener, err := net.Listen("tcp", ":9089")
	if err != nil {
		logger.InitLog.Fatalf("failed to bind SMF metrics port 9089: %v", err)
		return
	}
	logger.InitLog.Infof("SMF Prometheus metrics listening on %s/metrics", listener.Addr())
	err = http.Serve(listener, metricsHandler())
	if err != nil {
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

// SetSessStats preserves the per-node gauge used by the SMO active sessions card.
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

// UpdateLiveSubscriber maintains the SMF-owned live subscriber series and the
// grouped PDU-session count formerly maintained by metricfunc.
func UpdateLiveSubscriber(contextKey, imsi, ip, state, smfIP, dnn, slice, upf, upfAddr string, remove bool) {
	if contextKey == "" {
		contextKey = imsi
	}
	if contextKey == "" {
		return
	}

	current := liveSubscriber{imsi: imsi, ip: ip, state: state, smfIP: smfIP, dnn: dnn, slice: slice, upf: upf, upfAddr: upfAddr}
	currentGroup := sessionGroup{smfIP: smfIP, slice: slice, dnn: dnn, upf: upf}

	liveSubscriberMu.Lock()
	defer liveSubscriberMu.Unlock()

	previous, exists := liveSubscribers[contextKey]
	if exists {
		smfStats.coreSubscriber.DeleteLabelValues(previous.imsi, previous.ip, previous.state, previous.smfIP, previous.dnn, previous.slice, previous.upf, previous.upfAddr, contextKey)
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
	smfStats.coreSubscriber.WithLabelValues(imsi, ip, state, smfIP, dnn, slice, upf, upfAddr, contextKey).Set(1)
	smfStats.sessionGroups.WithLabelValues(smfIP, slice, dnn, upf).Set(liveSessionGroups[currentGroup])
}

func decrementSessionGroup(group sessionGroup) {
	count := liveSessionGroups[group] - 1
	if count <= 0 {
		delete(liveSessionGroups, group)
		// Keep the label series at zero so the SMO can distinguish an empty
		// group from a metric that has never been observed.
		smfStats.sessionGroups.WithLabelValues(group.smfIP, group.slice, group.dnn, group.upf).Set(0)
		return
	}
	liveSessionGroups[group] = count
	smfStats.sessionGroups.WithLabelValues(group.smfIP, group.slice, group.dnn, group.upf).Set(count)
}

// SetNfStatus exposes UPF association state directly from the SMF metrics endpoint.
func SetNfStatus(nfName, nfType string, connected bool) {
	value := 0.0
	if connected {
		value = 1
	}
	smfStats.nfStatus.WithLabelValues(nfName, nfType).Set(value)
}

// IncrementSmfSvcStats counts PDU messages directly in SMF, replacing metricfunc aggregation.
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

// Update SMO totals alongside the corresponding detailed counters at each call site.

// IncrementNoOfSessReqTotal counts PDU session requests.
func IncrementNoOfSessReqTotal() {
	smfStats.sessRequestTotal.Inc()
}

// IncrementNoOfSessionsTotal counts SM context creations.
func IncrementNoOfSessionsTotal() {
	smfStats.sessStatsTotal.Inc()
}

// IncrementSessFailureStatsTotal counts session failures.
func IncrementSessFailureStatsTotal() {
	smfStats.sessFailureTotal.Inc()
}

// IncrementSessReleaseStatsTotal counts session releases.
func IncrementSessReleaseStatsTotal() {
	smfStats.sessReleaseTotal.Inc()
}

// IncrementResSetupFailureStatsTotal counts resource setup failures.
func IncrementResSetupFailureStatsTotal() {
	smfStats.resSetupFailureTotal.Inc()
}

// IncrementN11MsgStatsTotal counts N11 messages.
func IncrementN11MsgStatsTotal() {
	smfStats.n11MsgTotal.Inc()
}

// IncrementSvcNrfMsgStatsTotal counts NRF messages.
func IncrementSvcNrfMsgStatsTotal() {
	smfStats.svcNrfMsgTotal.Inc()
}

// IncrementSvcPcfMsgStatsTotal counts PCF messages.
func IncrementSvcPcfMsgStatsTotal() {
	smfStats.svcPcfMsgTotal.Inc()
}

// IncrementSvcUdmMsgStatsTotal counts UDM messages.
func IncrementSvcUdmMsgStatsTotal() {
	smfStats.svcUdmMsgTotal.Inc()
}

// IncrementN4MsgStatsTotal counts N4 messages.
func IncrementN4MsgStatsTotal() {
	smfStats.n4MsgTotal.Inc()
}

// InitStats lets SMO display zero before the first event arrives.
func InitStats(smfID string) {
	smfStats.n11Msg.WithLabelValues(smfID, "", "In", "", "").Add(0)
	smfStats.n4Msg.WithLabelValues(smfID, "", "In", "", "").Add(0)
	smfStats.svcNrfMsg.WithLabelValues(smfID, "", "In", "", "").Add(0)
	smfStats.svcPcfMsg.WithLabelValues(smfID, "", "In", "", "").Add(0)
	smfStats.svcUdmMsg.WithLabelValues(smfID, "", "In", "", "").Add(0)
	smfStats.sessStats.WithLabelValues("", "").Add(0)
	smfStats.sessRequest.WithLabelValues(smfID, "", "").Add(0)
	smfStats.sessRelease.WithLabelValues("", "Out", "").Add(0)
	smfStats.sessFailure.WithLabelValues(smfID, "", "Out", "").Add(0)
	smfStats.resSetupFailure.WithLabelValues(smfID, "", "", "").Add(0)
	smfStats.sessRequestTotal.Add(0)
	smfStats.sessStatsTotal.Add(0)
	smfStats.sessFailureTotal.Add(0)
	smfStats.sessReleaseTotal.Add(0)
	smfStats.resSetupFailureTotal.Add(0)
	smfStats.n11MsgTotal.Add(0)
	smfStats.svcNrfMsgTotal.Add(0)
	smfStats.svcPcfMsgTotal.Add(0)
	smfStats.svcUdmMsgTotal.Add(0)
	smfStats.n4MsgTotal.Add(0)
}
