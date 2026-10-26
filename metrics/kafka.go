// SPDX-FileCopyrightText: 2022-present Intel Corporation
//
// SPDX-License-Identifier: Apache-2.0

// Kafka metric Producer
package metrics

import (
	mi "github.com/5GC-DEV/util-cdac/metricinfo"
	"github.com/omec-project/smf/factory"
	"github.com/segmentio/kafka-go"
)

type Writer struct {
	// Retained for source compatibility with existing tests/callers. It is
	// intentionally never initialized because metric events are now local.
	kafkaWriter *kafka.Writer
}

var StatWriter Writer

// InitialiseKafkaStream is kept as a compatibility shim. SMF metric events
// are exported directly through /metrics and no Kafka producer is required.
func InitialiseKafkaStream(_ *factory.Configuration) error {
	StatWriter = Writer{}
	return nil
}

func GetWriter() Writer {
	return StatWriter
}

// SendMessage is retained for compatibility; metric events are no longer sent
// to Kafka as part of the metricfunc removal.
func (writer Writer) SendMessage(_ []byte) error {
	return nil
}

// PublishPduSessEvent updates the local live subscriber/session metrics.
func (writer Writer) PublishPduSessEvent(ctxt mi.CoreSubscriber, op mi.SubscriberOp) error {
	UpdateLiveSubscriber(
		ctxt.SmfId, ctxt.Imsi, ctxt.IPAddress, ctxt.SmfSubState,
		ctxt.SmfIp, ctxt.Dnn, ctxt.Slice, ctxt.UpfName,
		op == mi.SubsOpDel,
	)
	return nil
}

var nfInstanceId string

// SetNfInstanceId sets the SMF instance identifier used by service metrics.
func SetNfInstanceId(s string) {
	nfInstanceId = s
}

// PublishMsgEvent increments the native SMF service-message counter.
func PublishMsgEvent(msgType mi.SmfMsgType) error {
	IncrementSmfSvcStats(nfInstanceId, msgType.String())
	return nil
}

// PublishNfStatusEvent updates the native NF status gauge.
func (writer Writer) PublishNfStatusEvent(msgEvent mi.MetricEvent) error {
	status := msgEvent.NfStatusData
	SetNfStatus(status.NfName, string(status.NfType), status.NfStatus == mi.NfStatusConnected)
	return nil
}
