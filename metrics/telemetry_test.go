// SPDX-FileCopyrightText: 2026 SMF contributors
//
// SPDX-License-Identifier: Apache-2.0

package metrics

import (
	"net/http/httptest"
	"strings"
	"testing"

	mi "github.com/5GC-DEV/util-cdac/metricinfo"
	"github.com/prometheus/client_golang/prometheus"
)

func TestDirectMetrics(t *testing.T) {
	old := smfStats
	smfStats = initSmfStats()
	defer func() { smfStats = old }()
	registry := prometheus.NewRegistry()
	registry.MustRegister(smfStats.sessionGroups, smfStats.coreSubscriber, smfStats.smfSvcStats, smfStats.nfStatus)
	check := func(name string, count int, value float64) {
		t.Helper()
		families, err := registry.Gather()
		if err != nil {
			t.Fatal(err)
		}
		got := 0
		for _, family := range families {
			if family.GetName() != name {
				continue
			}
			for _, m := range family.Metric {
				got++
				if v := m.GetGauge().GetValue() + m.GetCounter().GetValue(); v != value {
					t.Errorf("%s = %v, want %v", name, v, value)
				}
			}
		}
		if got != count {
			t.Fatalf("%s: got %d series, want %d", name, got, count)
		}
	}
	for _, msg := range []mi.SmfMsgType{
		mi.Smf_msg_type_pdu_sess_create_req, mi.Smf_msg_type_pdu_sess_create_rsp_success, mi.Smf_msg_type_pdu_sess_create_rsp_failure,
		mi.Smf_msg_type_pdu_sess_modify_req, mi.Smf_msg_type_pdu_sess_modify_rsp_success, mi.Smf_msg_type_pdu_sess_modify_rsp_failure,
		mi.Smf_msg_type_pdu_sess_release_req, mi.Smf_msg_type_pdu_sess_release_rsp_success, mi.Smf_msg_type_pdu_sess_release_rsp_failure,
	} {
		IncrementSmfSvcStats("smf", msg.String())
	}
	check("smf_svc_stats", 9, 1)
	SetNfStatus("upf", "UPF", true)
	check("nf_status", 1, 1)
	SetNfStatus("upf", "UPF", false)
	check("nf_status", 1, 0)
	update := func(ref string, remove bool) {
		UpdateLiveSubscriber(ref, "imsi", "ip", "CONNECTED", "smf", "dnn", "slice", "upf", "addr", remove)
	}
	update("a", false)
	update("a", false)
	update("b", false)
	check("core_subscriber", 2, 1)
	check("smf_pdu_sessions_by_group", 1, 2)
	update("a", true)
	update("a", true)
	check("core_subscriber", 1, 1)
	check("smf_pdu_sessions_by_group", 1, 1)
	update("b", true)
	check("core_subscriber", 0, 0)
	check("smf_pdu_sessions_by_group", 1, 0)
}

func TestMetricsHTTP(t *testing.T) {
	const id = "scrape-test"
	const msg = "smf_pdu_sess_create_req"
	defer smfStats.smfSvcStats.DeleteLabelValues(id, msg)
	IncrementSmfSvcStats(id, msg)
	response := httptest.NewRecorder()
	metricsHandler().ServeHTTP(response, httptest.NewRequest("GET", "/metrics", nil))
	const want = `smf_svc_stats{msgtype="smf_pdu_sess_create_req",smfid="scrape-test"} 1`
	if response.Code != 200 || !strings.Contains(response.Body.String(), want) {
		t.Fatalf("GET /metrics returned %d, expected sample %s", response.Code, want)
	}
}

func TestSMOCounters(t *testing.T) {
	old := smfStats
	smfStats = initSmfStats()
	defer func() { smfStats = old }()
	reg := prometheus.NewPedanticRegistry()
	previous := prometheus.DefaultRegisterer
	prometheus.DefaultRegisterer = reg
	defer func() { prometheus.DefaultRegisterer = previous }()
	if err := smfStats.register(); err != nil {
		t.Fatal(err)
	}
	InitStats("node")
	SetSessStats("node", 0)
	totals := []string{
		"smf_pdu_session_requested_total", "smf_pdu_session_created_total",
		"smf_pdu_session_failed_total", "smf_pdu_session_released_total",
		"smf_resource_setup_failed_total", "smf_n11_messages_total",
		"smf_n4_messages_total", "smf_nrf_messages_total", "smf_pcf_messages_total", "smf_udm_messages_total",
	}
	check := func(want float64) {
		t.Helper()
		families, err := reg.Gather()
		if err != nil {
			t.Fatal(err)
		}
		values := map[string]float64{}
		for _, family := range families {
			name := family.GetName()
			for _, sample := range family.Metric {
				if name == "smf_pdu_sessions" || name == "smf_pdu_sessions_total" {
					if len(sample.Label) != 1 || sample.Label[0].GetName() != "node_id" || sample.Label[0].GetValue() != "node" {
						t.Errorf("unexpected session labels: %v", sample.Label)
					}
				}
				values[name] += sample.GetCounter().GetValue() + sample.GetGauge().GetValue()
			}
		}
		for _, name := range totals {
			if v, ok := values[name]; !ok || v != want {
				t.Errorf("%s: present=%t value=%v want=%v", name, ok, v, want)
			}
		}
		for _, name := range []string{"n11_messages", "n4_messages", "nrf_messages", "pcf_messages", "udm_messages"} {
			if v, ok := values[name]; !ok || v != want {
				t.Errorf("%s: present=%t value=%v want=%v", name, ok, v, want)
			}
		}
		for _, name := range []string{"smf_pdu_sessions", "smf_pdu_sessions_total"} {
			if v, ok := values[name]; !ok || v != 5*want {
				t.Errorf("%s: present=%t value=%v want=%v", name, ok, v, 5*want)
			}
		}
	}
	check(0)
	for _, inc := range []func(string, string, string, string, string){IncrementN11MsgStats, IncrementN4MsgStats, IncrementSvcNrfMsgStats, IncrementSvcPcfMsgStats, IncrementSvcUdmMsgStats} {
		inc("node", "request", "In", "", "")
	}
	IncrementNoOfSessReq("node", "create", "success")
	IncrementNoOfSessions("create", "success")
	IncrementSessFailureStats("node", "create", "Out", "failure")
	IncrementSessReleaseStats("release", "Out", "")
	IncrementResSetupFailureStats("node", "test", "1", "internet")
	IncrementN11MsgStatsTotal()
	IncrementN4MsgStatsTotal()
	IncrementSvcNrfMsgStatsTotal()
	IncrementSvcPcfMsgStatsTotal()
	IncrementSvcUdmMsgStatsTotal()
	IncrementNoOfSessReqTotal()
	IncrementNoOfSessionsTotal()
	IncrementSessFailureStatsTotal()
	IncrementSessReleaseStatsTotal()
	IncrementResSetupFailureStatsTotal()
	SetSessStats("node", 5)
	check(1)
}
