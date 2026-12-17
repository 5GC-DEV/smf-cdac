// SPDX-FileCopyrightText: 2026 SMF contributors
//
// SPDX-License-Identifier: Apache-2.0

package metrics

import (
	"testing"

	mi "github.com/5GC-DEV/util-cdac/metricinfo"
	"github.com/prometheus/client_golang/prometheus"
)

func TestDirectMetrics(t *testing.T) {
	old := smfStats
	smfStats = initSmfStats()
	defer func() { smfStats = old }()
	registry := prometheus.NewRegistry()
	registry.MustRegister(smfStats.sessions, smfStats.coreSubscriber, smfStats.smfSvcStats, smfStats.nfStatus)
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
	check("smf_pdu_sessions", 1, 2)
	update("a", true)
	update("a", true)
	check("core_subscriber", 1, 1)
	check("smf_pdu_sessions", 1, 1)
	update("b", true)
	check("core_subscriber", 0, 0)
	check("smf_pdu_sessions", 1, 0)
}
