package apiserver

import (
	"maps"
	"strings"
	"time"

	streamv1 "github.com/benebsworth/paprika/internal/api/paprika/stream/v1"
	"github.com/benebsworth/paprika/internal/stream"
)

func protoFilterToStream(pf *streamv1.StreamFilter) stream.Filter {
	var f stream.Filter
	if pf == nil {
		return f
	}
	f.Clusters = sliceToSet(pf.GetClusters())
	f.Namespaces = sliceToSet(pf.GetNamespaces())
	f.ExcludeNamespaces = sliceToSet(pf.GetExcludeNamespaces())
	f.Applications = sliceToSet(pf.GetApplications())
	f.Kinds = sliceToSet(pf.GetKinds())
	f.APIVersions = sliceToSet(pf.GetApiVersions())
	f.APIGroups = sliceToSet(pf.GetApiGroups())
	f.Reasons = sliceToSet(pf.GetReasons())
	if len(pf.GetSignals()) > 0 {
		f.Signals = make(map[string]bool, len(pf.GetSignals()))
		for _, sig := range pf.GetSignals() {
			if kind := protoSignalToStream(sig); kind != "" {
				f.Signals[string(kind)] = true
			}
		}
	}
	if len(pf.GetWireEncodings()) > 0 {
		f.WireEncodings = make(map[string]bool, len(pf.GetWireEncodings()))
		for _, wire := range pf.GetWireEncodings() {
			if w := protoWireToStream(wire); w != "" {
				f.WireEncodings[string(w)] = true
			}
		}
	}
	if len(pf.GetLabelSelector()) > 0 {
		f.LabelSelector = maps.Clone(pf.GetLabelSelector())
	}
	f.MinSeverity = protoSeverityToStream(pf.GetMinSeverity())
	f.Search = strings.TrimSpace(pf.GetSearch())
	if sec := pf.GetWindowSeconds(); sec > 0 {
		f.Window = time.Duration(sec) * time.Second
	}
	return f
}

var protoWireToStreamMap = map[streamv1.StreamWireEncoding]stream.WireEncoding{
	streamv1.StreamWireEncoding_STREAM_WIRE_ENCODING_K8S_PROTOBUF:          stream.WireK8sProtobuf,
	streamv1.StreamWireEncoding_STREAM_WIRE_ENCODING_CRD_METADATA_PROTOBUF: stream.WireCRDMetadataProto,
	streamv1.StreamWireEncoding_STREAM_WIRE_ENCODING_CRD_FULL_JSON:         stream.WireCRDFullJSON,
	streamv1.StreamWireEncoding_STREAM_WIRE_ENCODING_TELEMETRY:             stream.WireTelemetry,
	streamv1.StreamWireEncoding_STREAM_WIRE_ENCODING_DERIVED:               stream.WireDerived,
}

func protoWireToStream(wire streamv1.StreamWireEncoding) stream.WireEncoding {
	return protoWireToStreamMap[wire]
}

func sliceToSet(items []string) map[string]bool {
	if len(items) == 0 {
		return nil
	}
	out := make(map[string]bool, len(items))
	for _, item := range items {
		if clean := strings.TrimSpace(item); clean != "" {
			out[clean] = true
		}
	}
	return out
}

var protoSignalToStreamMap = map[streamv1.StreamSignalKind]stream.SignalKind{
	streamv1.StreamSignalKind_STREAM_SIGNAL_KIND_K8S_EVENT:    stream.SignalK8sEvent,
	streamv1.StreamSignalKind_STREAM_SIGNAL_KIND_K8S_RESOURCE: stream.SignalK8sResource,
	streamv1.StreamSignalKind_STREAM_SIGNAL_KIND_LOG:          stream.SignalLog,
	streamv1.StreamSignalKind_STREAM_SIGNAL_KIND_METRIC:       stream.SignalMetric,
	streamv1.StreamSignalKind_STREAM_SIGNAL_KIND_TRACE:        stream.SignalTrace,
	streamv1.StreamSignalKind_STREAM_SIGNAL_KIND_ALERT:        stream.SignalAlert,
	streamv1.StreamSignalKind_STREAM_SIGNAL_KIND_ROLLOUT:      stream.SignalRollout,
	streamv1.StreamSignalKind_STREAM_SIGNAL_KIND_ANOMALY:      stream.SignalAnomaly,
}

func protoSignalToStream(sig streamv1.StreamSignalKind) stream.SignalKind {
	return protoSignalToStreamMap[sig]
}

func streamSignalToProto(kind stream.SignalKind) streamv1.StreamSignalKind {
	switch kind {
	case stream.SignalK8sEvent:
		return streamv1.StreamSignalKind_STREAM_SIGNAL_KIND_K8S_EVENT
	case stream.SignalK8sResource:
		return streamv1.StreamSignalKind_STREAM_SIGNAL_KIND_K8S_RESOURCE
	case stream.SignalLog:
		return streamv1.StreamSignalKind_STREAM_SIGNAL_KIND_LOG
	case stream.SignalMetric:
		return streamv1.StreamSignalKind_STREAM_SIGNAL_KIND_METRIC
	case stream.SignalTrace:
		return streamv1.StreamSignalKind_STREAM_SIGNAL_KIND_TRACE
	case stream.SignalAlert:
		return streamv1.StreamSignalKind_STREAM_SIGNAL_KIND_ALERT
	case stream.SignalRollout:
		return streamv1.StreamSignalKind_STREAM_SIGNAL_KIND_ROLLOUT
	case stream.SignalAnomaly:
		return streamv1.StreamSignalKind_STREAM_SIGNAL_KIND_ANOMALY
	default:
		return streamv1.StreamSignalKind_STREAM_SIGNAL_KIND_UNSPECIFIED
	}
}

func protoSeverityToStream(sev streamv1.StreamSeverity) stream.Severity {
	switch sev {
	case streamv1.StreamSeverity_STREAM_SEVERITY_INFO:
		return stream.SeverityInfo
	case streamv1.StreamSeverity_STREAM_SEVERITY_WARNING:
		return stream.SeverityWarning
	case streamv1.StreamSeverity_STREAM_SEVERITY_ERROR:
		return stream.SeverityError
	case streamv1.StreamSeverity_STREAM_SEVERITY_CRITICAL:
		return stream.SeverityCritical
	case streamv1.StreamSeverity_STREAM_SEVERITY_UNSPECIFIED:
		return 0
	default:
		return 0
	}
}

func streamSeverityToProto(sev stream.Severity) streamv1.StreamSeverity {
	switch sev {
	case stream.SeverityInfo:
		return streamv1.StreamSeverity_STREAM_SEVERITY_INFO
	case stream.SeverityWarning:
		return streamv1.StreamSeverity_STREAM_SEVERITY_WARNING
	case stream.SeverityError:
		return streamv1.StreamSeverity_STREAM_SEVERITY_ERROR
	case stream.SeverityCritical:
		return streamv1.StreamSeverity_STREAM_SEVERITY_CRITICAL
	default:
		return streamv1.StreamSeverity_STREAM_SEVERITY_INFO
	}
}

func streamWireToProto(w stream.WireEncoding) streamv1.StreamWireEncoding {
	switch w {
	case stream.WireK8sProtobuf:
		return streamv1.StreamWireEncoding_STREAM_WIRE_ENCODING_K8S_PROTOBUF
	case stream.WireCRDMetadataProto:
		return streamv1.StreamWireEncoding_STREAM_WIRE_ENCODING_CRD_METADATA_PROTOBUF
	case stream.WireCRDFullJSON:
		return streamv1.StreamWireEncoding_STREAM_WIRE_ENCODING_CRD_FULL_JSON
	case stream.WireTelemetry:
		return streamv1.StreamWireEncoding_STREAM_WIRE_ENCODING_TELEMETRY
	case stream.WireDerived:
		return streamv1.StreamWireEncoding_STREAM_WIRE_ENCODING_DERIVED
	default:
		return streamv1.StreamWireEncoding_STREAM_WIRE_ENCODING_UNSPECIFIED
	}
}

func streamFocusTierToProto(tier stream.FocusTier) streamv1.FocusTier {
	switch tier {
	case stream.FocusCool:
		return streamv1.FocusTier_FOCUS_TIER_COOL
	case stream.FocusWarm:
		return streamv1.FocusTier_FOCUS_TIER_WARM
	case stream.FocusHot:
		return streamv1.FocusTier_FOCUS_TIER_HOT
	case stream.FocusPinned:
		return streamv1.FocusTier_FOCUS_TIER_PINNED
	default:
		return streamv1.FocusTier_FOCUS_TIER_COOL
	}
}

func streamAnomalyStatusToProto(status stream.AnomalyStatus) streamv1.AnomalyStatus {
	switch status {
	case stream.AnomalyActive:
		return streamv1.AnomalyStatus_ANOMALY_STATUS_ACTIVE
	case stream.AnomalyEscalating:
		return streamv1.AnomalyStatus_ANOMALY_STATUS_ESCALATING
	case stream.AnomalyMitigating:
		return streamv1.AnomalyStatus_ANOMALY_STATUS_MITIGATING
	case stream.AnomalyAcknowledged:
		return streamv1.AnomalyStatus_ANOMALY_STATUS_ACKNOWLEDGED
	case stream.AnomalyResolved:
		return streamv1.AnomalyStatus_ANOMALY_STATUS_RESOLVED
	default:
		return streamv1.AnomalyStatus_ANOMALY_STATUS_ACTIVE
	}
}

func streamDrilldownKindToProto(kind stream.DrilldownKind) streamv1.DrilldownKind {
	switch kind {
	case stream.DrilldownDashboard:
		return streamv1.DrilldownKind_DRILLDOWN_KIND_DASHBOARD
	case stream.DrilldownApplication:
		return streamv1.DrilldownKind_DRILLDOWN_KIND_APPLICATION
	case stream.DrilldownLogs:
		return streamv1.DrilldownKind_DRILLDOWN_KIND_LOGS
	case stream.DrilldownAlerts:
		return streamv1.DrilldownKind_DRILLDOWN_KIND_ALERTS
	case stream.DrilldownEvents:
		return streamv1.DrilldownKind_DRILLDOWN_KIND_EVENTS
	case stream.DrilldownRollout:
		return streamv1.DrilldownKind_DRILLDOWN_KIND_ROLLOUT
	case stream.DrilldownCluster:
		return streamv1.DrilldownKind_DRILLDOWN_KIND_CLUSTER
	case stream.DrilldownTrace:
		return streamv1.DrilldownKind_DRILLDOWN_KIND_TRACE
	default:
		return streamv1.DrilldownKind_DRILLDOWN_KIND_UNSPECIFIED
	}
}

func streamEntityToProto(e *stream.EntityKey) *streamv1.StreamEntity {
	return &streamv1.StreamEntity{
		Cluster:     e.Cluster,
		Namespace:   e.Namespace,
		Application: e.Application,
		Kind:        e.Kind,
		Name:        e.Name,
		Pod:         e.Pod,
		Container:   e.Container,
		ApiVersion:  e.APIVersion,
	}
}

func streamRecordToProto(rec *stream.Record) *streamv1.StreamRecord {
	out := &streamv1.StreamRecord{
		Sequence:        rec.Sequence,
		Id:              rec.ID,
		TimestampMs:     rec.Timestamp.UnixMilli(),
		Signal:          streamSignalToProto(rec.Signal),
		Severity:        streamSeverityToProto(rec.Severity),
		Entity:          streamEntityToProto(&rec.Entity),
		Source:          rec.Source,
		WireEncoding:    streamWireToProto(rec.WireEncoding),
		Summary:         rec.Summary,
		Body:            rec.Body,
		Labels:          rec.Labels,
		TraceId:         rec.TraceID,
		SpanDurationMs:  rec.SpanDurationMs,
		ResourceVersion: rec.ResourceVersion,
		CoalescedCount:  rec.CoalescedCount,
		AnomalyId:       rec.AnomalyID,
	}
	if rec.Metric != nil {
		out.Metric = &streamv1.MetricReading{
			MetricName:   rec.Metric.MetricName,
			Value:        rec.Metric.Value,
			BaselineMean: rec.Metric.BaselineMean,
			ZScore:       rec.Metric.ZScore,
			Unit:         rec.Metric.Unit,
		}
	}
	return out
}

func streamAnomalyToProto(ev *stream.AnomalyEvent) *streamv1.AnomalyEvent {
	signals := make([]streamv1.StreamSignalKind, 0, len(ev.AffectedSignals))
	for _, s := range ev.AffectedSignals {
		signals = append(signals, streamSignalToProto(s))
	}
	evidence := make([]*streamv1.AnomalyEvidence, 0, len(ev.Evidence))
	for i := range ev.Evidence {
		item := &ev.Evidence[i]
		evidence = append(evidence, &streamv1.AnomalyEvidence{
			TimestampMs: item.Timestamp.UnixMilli(),
			Signal:      streamSignalToProto(item.Signal),
			Severity:    streamSeverityToProto(item.Severity),
			Summary:     item.Summary,
			Detail:      item.Detail,
			Source:      item.Source,
			TraceId:     item.TraceID,
		})
	}
	drilldowns := make([]*streamv1.DrilldownLink, 0, len(ev.Drilldowns))
	for i := range ev.Drilldowns {
		d := &ev.Drilldowns[i]
		drilldowns = append(drilldowns, &streamv1.DrilldownLink{
			Kind:     streamDrilldownKindToProto(d.Kind),
			Label:    d.Label,
			Href:     d.Href,
			TargetId: d.TargetID,
		})
	}
	return &streamv1.AnomalyEvent{
		Id:              ev.ID,
		Sequence:        ev.Sequence,
		Fingerprint:     ev.Fingerprint,
		Title:           ev.Title,
		Summary:         ev.Summary,
		Detector:        ev.Detector,
		Severity:        streamSeverityToProto(ev.Severity),
		Confidence:      ev.Confidence,
		Status:          streamAnomalyStatusToProto(ev.Status),
		FirstSeenMs:     ev.FirstSeen.UnixMilli(),
		LastSeenMs:      ev.LastSeen.UnixMilli(),
		OccurrenceCount: ev.OccurrenceCount,
		Entity:          streamEntityToProto(&ev.Entity),
		AffectedSignals: signals,
		Evidence:        evidence,
		Metadata:        maps.Clone(ev.Metadata),
		Drilldowns:      drilldowns,
		CausalityHint:   ev.CausalityHint,
	}
}

func streamFocusTargetToProto(t *stream.FocusTarget) *streamv1.FocusTarget {
	return &streamv1.FocusTarget{
		Key:             t.Key,
		Cluster:         t.Cluster,
		Namespace:       t.Namespace,
		Application:     t.Application,
		Score:           t.Score,
		Tier:            streamFocusTierToProto(t.Tier),
		Pinned:          t.Pinned,
		ActiveLogTails:  clampInt32(t.ActiveLogTails),
		CrdFullPromoted: t.CRDFullPromoted,
		AnomalyCount:    clampInt32(t.AnomalyCount),
		LastActivityMs:  t.LastActivity.UnixMilli(),
		TopReason:       t.TopReason,
	}
}

func streamHorizonStatsToProto(stats *stream.HorizonStats) *streamv1.HorizonStats {
	var oldestMs int64
	if !stats.OldestTimestamp.IsZero() {
		oldestMs = stats.OldestTimestamp.UnixMilli()
	}
	return &streamv1.HorizonStats{
		MaxBytes:             stats.MaxBytes,
		UsedBytes:            stats.UsedBytes,
		MaxRecords:           clampInt32(stats.MaxRecords),
		BufferedRecords:      clampInt32(stats.BufferedRecords),
		HotWindowSeconds:     clampInt32(int(stats.HotWindow.Seconds())),
		WarmWindowSeconds:    clampInt32(int(stats.WarmWindow.Seconds())),
		OldestSequence:       stats.OldestSequence,
		LatestSequence:       stats.LatestSequence,
		OldestTimestampMs:    oldestMs,
		EvictedCount:         stats.EvictedCount,
		CoalescedCount:       stats.CoalescedCount,
		DroppedCount:         stats.DroppedCount,
		IngestRatePerSec:     stats.IngestRatePerSec,
		HotEntities:          clampInt32(stats.HotEntities),
		WarmEntities:         clampInt32(stats.WarmEntities),
		ActiveLogTails:       clampInt32(stats.ActiveLogTails),
		MaxLogTails:          clampInt32(stats.MaxLogTails),
		ProtobufWatchers:     clampInt32(stats.ProtobufWatchers),
		CrdMetadataWatchers:  clampInt32(stats.CRDMetadataWatchers),
		CrdFullPromotions:    clampInt32(stats.CRDFullPromotions),
		ActiveAnomalies:      clampInt32(stats.ActiveAnomalies),
		MemoryPressureRatio:  stats.MemoryPressureRatio,
		ActiveSubscriptions:  clampInt32(stats.ActiveSubscriptions),
		FilteredIngressCount: stats.FilteredIngressCount,
		ObservedClusters:     append([]string(nil), stats.ObservedClusters...),
		ObservedNamespaces:   append([]string(nil), stats.ObservedNamespaces...),
		ObservedKinds:        append([]string(nil), stats.ObservedKinds...),
		HeapInuseBytes:       stats.HeapInuseBytes,
		CacheBytes:           stats.CacheBytes,
		DiskBytes:            stats.DiskBytes,
		CpuUtilizationPct:    stats.CPUUtilizationPct,
		StreamCpuSeconds:     stats.StreamCPUSeconds,
		CacheHitRatio:        stats.CacheHitRatio,
		Goroutines:           stats.Goroutines,
		GcCycles:             stats.GCCycles,
	}
}

func streamCapsuleStatusToProto(st stream.CapsuleStatus) streamv1.CapsuleStatus {
	switch st {
	case stream.CapsuleCapturing:
		return streamv1.CapsuleStatus_CAPSULE_STATUS_CAPTURING
	case stream.CapsuleSealed:
		return streamv1.CapsuleStatus_CAPSULE_STATUS_SEALED
	default:
		return streamv1.CapsuleStatus_CAPSULE_STATUS_UNSPECIFIED
	}
}

func streamTriggerKindToProto(k stream.CaptureTriggerKind) streamv1.CaptureTriggerKind {
	switch k {
	case stream.TriggerAnomaly:
		return streamv1.CaptureTriggerKind_CAPTURE_TRIGGER_KIND_ANOMALY
	case stream.TriggerAppFailure:
		return streamv1.CaptureTriggerKind_CAPTURE_TRIGGER_KIND_APP_FAILURE
	case stream.TriggerManual:
		return streamv1.CaptureTriggerKind_CAPTURE_TRIGGER_KIND_MANUAL
	case stream.TriggerContagion:
		return streamv1.CaptureTriggerKind_CAPTURE_TRIGGER_KIND_CONTAGION
	case stream.TriggerCEL:
		return streamv1.CaptureTriggerKind_CAPTURE_TRIGGER_KIND_CEL_RULE
	default:
		return streamv1.CaptureTriggerKind_CAPTURE_TRIGGER_KIND_UNSPECIFIED
	}
}

func streamTimeMs(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.UnixMilli()
}

func streamSuspectChangeToProto(ch *stream.SuspectChange) *streamv1.SuspectChange {
	return &streamv1.SuspectChange{
		TimestampMs: streamTimeMs(ch.Timestamp),
		Kind:        ch.Kind,
		Summary:     ch.Summary,
		Entity:      streamEntityToProto(&ch.Entity),
		Revision:    ch.Revision,
		Confidence:  ch.Confidence,
		LeadSeconds: ch.LeadSeconds,
		Labels:      maps.Clone(ch.Labels),
	}
}

func streamCausalEdgeToProto(edge *stream.CausalEdge) *streamv1.CausalEdge {
	return &streamv1.CausalEdge{
		FromStage:   edge.FromStage,
		ToStage:     edge.ToStage,
		TimestampMs: streamTimeMs(edge.Timestamp),
		Relation:    edge.Relation,
		Description: edge.Description,
		Confidence:  edge.Confidence,
	}
}

func streamNovelLogToProto(sig *stream.NovelLogSignature) *streamv1.NovelLogSignature {
	return &streamv1.NovelLogSignature{
		Hash:        sig.Hash,
		Template:    sig.Template,
		Sample:      sig.Sample,
		Count:       sig.Count,
		FirstSeenMs: streamTimeMs(sig.FirstSeen),
		LastSeenMs:  streamTimeMs(sig.LastSeen),
	}
}

func streamResourceSnapshotToProto(snap *stream.ResourceSnapshot) *streamv1.ResourceSnapshot {
	return &streamv1.ResourceSnapshot{
		CapturedAtMs: streamTimeMs(snap.CapturedAt),
		Cluster:      snap.Cluster,
		Namespace:    snap.Namespace,
		Kind:         snap.Kind,
		Name:         snap.Name,
		Phase:        snap.Phase,
		Health:       snap.Health,
		Summary:      snap.Summary,
		Details:      maps.Clone(snap.Details),
	}
}

func streamContagionToProto(a *stream.ContagionAlert) *streamv1.ContagionAlert {
	hits := make([]*streamv1.ContagionClusterHit, 0, len(a.AffectedClusters))
	for i := range a.AffectedClusters {
		h := &a.AffectedClusters[i]
		hits = append(hits, &streamv1.ContagionClusterHit{
			Cluster:     h.Cluster,
			FirstSeenMs: streamTimeMs(h.FirstSeen),
			LastSeenMs:  streamTimeMs(h.LastSeen),
			Occurrences: h.Occurrences,
			Namespaces:  append([]string(nil), h.Namespaces...),
			Apps:        append([]string(nil), h.Apps...),
		})
	}
	return &streamv1.ContagionAlert{
		Id:                   a.ID,
		Signature:            a.Signature,
		Detector:             a.Detector,
		Severity:             streamSeverityToProto(a.Severity),
		Title:                a.Title,
		SampleSummary:        a.SampleSummary,
		AffectedClusters:     hits,
		SpreadVelocityPerMin: a.SpreadVelocityPerMin,
		TotalOccurrences:     a.TotalOccurrences,
		CapsuleIds:           append([]string(nil), a.CapsuleIDs...),
		FirstSeenMs:          streamTimeMs(a.FirstSeen),
		LastSeenMs:           streamTimeMs(a.LastSeen),
	}
}

func streamFlightRecorderStatsToProto(st *stream.FlightRecorderStats) *streamv1.FlightRecorderStats {
	return &streamv1.FlightRecorderStats{
		Enabled:          st.Enabled,
		ActiveCaptures:   clampInt32(st.ActiveCaptures),
		TotalTriggered:   st.TotalTriggered,
		TotalSealed:      st.TotalSealed,
		ActiveContagions: clampInt32(st.ActiveContagion),
		Store: &streamv1.PersistentStoreStats{
			Persistent:        st.Store.Persistent,
			StoredCapsules:    clampInt32(st.Store.StoredCapsules),
			PinnedCapsules:    clampInt32(st.Store.PinnedCapsules),
			MaxCapsules:       clampInt32(st.Store.MaxCapsules),
			UsedDiskBytes:     st.Store.UsedDiskBytes,
			MaxDiskBytes:      st.Store.MaxDiskBytes,
			UncompressedBytes: st.Store.UncompressedBytes,
			CompressionRatio:  st.Store.CompressionRatio,
			EvictedCount:      st.Store.EvictedCount,
			EvictedBytes:      st.Store.EvictedBytes,
			ExpiredCount:      st.Store.ExpiredCount,
			HotCacheHits:      st.Store.HotCacheHits,
			HotCacheMisses:    st.Store.HotCacheMisses,
			DiskReads:         st.Store.DiskReads,
			DiskWrites:        st.Store.DiskWrites,
		},
	}
}

func streamCapsuleSummaryToProto(sum *stream.IncidentCapsuleSummary) *streamv1.IncidentCapsuleSummary {
	sigs := make([]streamv1.StreamSignalKind, 0, len(sum.AffectedSignals))
	for _, s := range sum.AffectedSignals {
		sigs = append(sigs, streamSignalToProto(s))
	}
	suspects := make([]*streamv1.SuspectChange, 0, len(sum.SuspectChanges))
	for i := range sum.SuspectChanges {
		suspects = append(suspects, streamSuspectChangeToProto(&sum.SuspectChanges[i]))
	}
	return &streamv1.IncidentCapsuleSummary{
		Id:                sum.ID,
		Status:            streamCapsuleStatusToProto(sum.Status),
		TriggerKind:       streamTriggerKindToProto(sum.TriggerKind),
		TriggerReason:     sum.TriggerReason,
		AnomalyId:         sum.AnomalyID,
		ContagionId:       sum.ContagionID,
		Title:             sum.Title,
		Severity:          streamSeverityToProto(sum.Severity),
		Entity:            streamEntityToProto(&sum.Entity),
		TriggeredAtMs:     streamTimeMs(sum.TriggeredAt),
		WindowStartMs:     streamTimeMs(sum.WindowStart),
		WindowEndMs:       streamTimeMs(sum.WindowEnd),
		SealedAtMs:        streamTimeMs(sum.SealedAt),
		LastAccessedAtMs:  streamTimeMs(sum.LastAccessedAt),
		Pinned:            sum.Pinned,
		RecordCount:       clampInt32(sum.RecordCount),
		PreTriggerCount:   clampInt32(sum.PreTriggerCount),
		PostTriggerCount:  clampInt32(sum.PostTriggerCount),
		AffectedSignals:   sigs,
		TraceIds:          append([]string(nil), sum.TraceIDs...),
		SuspectChanges:    suspects,
		CompressedBytes:   sum.CompressedBytes,
		UncompressedBytes: sum.UncompressedBytes,
		Brief:             sum.Brief,
		TriggerRuleId:     sum.TriggerRuleID,
	}
}

func streamCapsuleToProto(c *stream.IncidentCapsule) *streamv1.IncidentCapsule {
	out := &streamv1.IncidentCapsule{
		Summary:           streamCapsuleSummaryToProto(&c.Summary),
		Records:           make([]*streamv1.StreamRecord, 0, len(c.Records)),
		CausalEdges:       make([]*streamv1.CausalEdge, 0, len(c.CausalEdges)),
		NovelLogTemplates: make([]*streamv1.NovelLogSignature, 0, len(c.NovelLogTemplates)),
		ResourceSnapshots: make([]*streamv1.ResourceSnapshot, 0, len(c.ResourceSnapshots)),
		Drilldowns:        make([]*streamv1.DrilldownLink, 0, len(c.Drilldowns)),
	}
	if c.Anomaly != nil {
		out.Anomaly = streamAnomalyToProto(c.Anomaly)
	}
	for i := range c.Records {
		out.Records = append(out.Records, streamRecordToProto(&c.Records[i]))
	}
	for i := range c.CausalEdges {
		out.CausalEdges = append(out.CausalEdges, streamCausalEdgeToProto(&c.CausalEdges[i]))
	}
	for i := range c.NovelLogTemplates {
		out.NovelLogTemplates = append(out.NovelLogTemplates, streamNovelLogToProto(&c.NovelLogTemplates[i]))
	}
	for i := range c.ResourceSnapshots {
		out.ResourceSnapshots = append(out.ResourceSnapshots, streamResourceSnapshotToProto(&c.ResourceSnapshots[i]))
	}
	for i := range c.Drilldowns {
		d := &c.Drilldowns[i]
		out.Drilldowns = append(out.Drilldowns, &streamv1.DrilldownLink{
			Kind:     streamDrilldownKindToProto(d.Kind),
			Label:    d.Label,
			Href:     d.Href,
			TargetId: d.TargetID,
		})
	}
	return out
}

func streamRolloutVerdictToProto(v stream.RolloutVerdict) streamv1.RolloutVerdict {
	switch v {
	case stream.VerdictHealthy:
		return streamv1.RolloutVerdict_ROLLOUT_VERDICT_HEALTHY
	case stream.VerdictHold:
		return streamv1.RolloutVerdict_ROLLOUT_VERDICT_HOLD
	case stream.VerdictRollback:
		return streamv1.RolloutVerdict_ROLLOUT_VERDICT_ROLLBACK
	default:
		return streamv1.RolloutVerdict_ROLLOUT_VERDICT_UNSPECIFIED
	}
}

func streamWaveBreakerStateToProto(st stream.WaveBreakerState) streamv1.WaveBreakerState {
	switch st {
	case stream.WaveBreakerTripped:
		return streamv1.WaveBreakerState_WAVE_BREAKER_STATE_TRIPPED
	case stream.WaveBreakerOverridden:
		return streamv1.WaveBreakerState_WAVE_BREAKER_STATE_OVERRIDDEN
	default:
		return streamv1.WaveBreakerState_WAVE_BREAKER_STATE_UNSPECIFIED
	}
}

func streamRolloutGuardToProto(g *stream.RolloutGuardStatus) *streamv1.RolloutGuardStatus {
	novel := make([]*streamv1.NovelLogSignature, 0, len(g.Delta.NovelCanaryLogTemplates))
	for i := range g.Delta.NovelCanaryLogTemplates {
		novel = append(novel, streamNovelLogToProto(&g.Delta.NovelCanaryLogTemplates[i]))
	}
	return &streamv1.RolloutGuardStatus{
		Id:             g.ID,
		Cluster:        g.Cluster,
		Namespace:      g.Namespace,
		RolloutName:    g.RolloutName,
		Application:    g.Application,
		CanaryRevision: g.CanaryRevision,
		CanaryWeight:   g.CanaryWeight,
		Verdict:        streamRolloutVerdictToProto(g.Verdict),
		Score:          g.Score,
		Reasons:        append([]string(nil), g.Reasons...),
		Delta: &streamv1.RolloutSignalDelta{
			CanaryLogErrors:         g.Delta.CanaryLogErrors,
			StableLogErrors:         g.Delta.StableLogErrors,
			NovelCanaryLogTemplates: novel,
			CanaryK8SFailures:       g.Delta.CanaryK8sFailures,
			StableK8SFailures:       g.Delta.StableK8sFailures,
			CanaryTraceErrors:       g.Delta.CanaryTraceErrors,
			StableTraceErrors:       g.Delta.StableTraceErrors,
			CanaryTraceLatencyMs:    g.Delta.CanaryTraceLatencyMs,
			StableTraceLatencyMs:    g.Delta.StableTraceLatencyMs,
			CanaryMetricMaxZ:        g.Delta.CanaryMetricMaxZ,
			StableMetricMaxZ:        g.Delta.StableMetricMaxZ,
		},
		CapsuleId:     g.CapsuleID,
		WaveBreakerId: g.WaveBreakerID,
		StartedAtMs:   streamTimeMs(g.StartedAt),
		UpdatedAtMs:   streamTimeMs(g.UpdatedAt),
		ExpiresAtMs:   streamTimeMs(g.ExpiresAt),
		Active:        g.Active,
	}
}

func streamWaveBreakerToProto(b *stream.WaveBreaker) *streamv1.WaveBreaker {
	return &streamv1.WaveBreaker{
		Id:                   b.ID,
		ScopeKey:             b.ScopeKey,
		Namespace:            b.Namespace,
		Application:          b.Application,
		Pipeline:             b.Pipeline,
		State:                streamWaveBreakerStateToProto(b.State),
		TriggerSource:        b.TriggerSource,
		Reason:               b.Reason,
		ContagionId:          b.ContagionID,
		RolloutId:            b.RolloutID,
		CapsuleId:            b.CapsuleID,
		AffectedClusters:     append([]string(nil), b.AffectedClusters...),
		ProtectedClusters:    append([]string(nil), b.ProtectedClusters...),
		SpreadVelocityPerMin: b.SpreadVelocityPerMin,
		TrippedAtMs:          streamTimeMs(b.TrippedAt),
		UpdatedAtMs:          streamTimeMs(b.UpdatedAt),
		ResetAtMs:            streamTimeMs(b.ResetAt),
		ResetBy:              b.ResetBy,
		ResetReason:          b.ResetReason,
	}
}

func streamRecordingTriggerToProto(r *stream.RecordingTriggerRule) *streamv1.RecordingTriggerRule {
	if r == nil {
		return nil
	}
	var sev streamv1.StreamSeverity
	if r.Severity != 0 {
		sev = streamSeverityToProto(r.Severity)
	}
	return &streamv1.RecordingTriggerRule{
		Id:                r.ID,
		Name:              r.Name,
		Description:       r.Description,
		Expression:        r.Expression,
		Enabled:           r.Enabled,
		Cluster:           r.Cluster,
		Namespace:         r.Namespace,
		Application:       r.Application,
		Severity:          sev,
		PreWindowSeconds:  clampInt32(int(r.PreWindow.Seconds())),
		PostWindowSeconds: clampInt32(int(r.PostWindow.Seconds())),
		CooldownSeconds:   clampInt32(int(r.Cooldown.Seconds())),
		SealImmediately:   r.SealImmediate,
		CreatedAtMs:       streamTimeMs(r.CreatedAt),
		UpdatedAtMs:       streamTimeMs(r.UpdatedAt),
		LastTriggeredAtMs: streamTimeMs(r.LastTriggeredAt),
		LastCapsuleId:     r.LastCapsuleID,
		HitCount:          r.HitCount,
		LastError:         r.LastError,
	}
}

func protoRecordingTriggerToStream(p *streamv1.RecordingTriggerRule) *stream.RecordingTriggerRule {
	if p == nil {
		return nil
	}
	return &stream.RecordingTriggerRule{
		ID:            p.GetId(),
		Name:          p.GetName(),
		Description:   p.GetDescription(),
		Expression:    p.GetExpression(),
		Enabled:       p.GetEnabled(),
		Cluster:       p.GetCluster(),
		Namespace:     p.GetNamespace(),
		Application:   p.GetApplication(),
		Severity:      protoSeverityToStream(p.GetSeverity()),
		PreWindow:     time.Duration(max(p.GetPreWindowSeconds(), 0)) * time.Second,
		PostWindow:    time.Duration(max(p.GetPostWindowSeconds(), 0)) * time.Second,
		Cooldown:      time.Duration(max(p.GetCooldownSeconds(), 0)) * time.Second,
		SealImmediate: p.GetSealImmediately(),
	}
}

func streamTriggerSchemaToProto(snap *stream.TriggerSchemaSnapshot) *streamv1.GetRecordingTriggerSchemaResponse {
	if snap == nil {
		return &streamv1.GetRecordingTriggerSchemaResponse{}
	}
	types := make([]*streamv1.TriggerSchemaType, 0, len(snap.Types))
	for i := range snap.Types {
		t := &snap.Types[i]
		fields := make([]*streamv1.TriggerSchemaField, 0, len(t.Fields))
		for j := range t.Fields {
			f := &t.Fields[j]
			fields = append(fields, &streamv1.TriggerSchemaField{
				Path:             f.Path,
				CelExpr:          f.CELExpr,
				ValueType:        f.ValueType,
				Description:      f.Description,
				EnumValues:       f.EnumValues,
				ExampleValues:    f.ExampleValues,
				RequiresHasCheck: f.RequiresHasCheck,
				Source:           f.Source,
				ArrayItemType:    f.ArrayItemType,
				PreserveUnknown:  f.PreserveUnknown,
			})
		}
		fieldCount := t.FieldCount
		if fieldCount == 0 {
			fieldCount = len(t.Fields)
		}
		types = append(types, &streamv1.TriggerSchemaType{
			Id:          t.ID,
			Kind:        t.Kind,
			ApiVersion:  t.APIVersion,
			Group:       t.Group,
			Version:     t.Version,
			Resource:    t.Resource,
			Category:    string(t.Category),
			Description: t.Description,
			Clusters:    t.Clusters,
			Namespaced:  t.Namespaced,
			SignalHint:  t.SignalHint,
			Fields:      fields,
			FieldCount:  clampInt32(fieldCount),
		})
	}
	return &streamv1.GetRecordingTriggerSchemaResponse{
		Types: types,
		RuntimeValues: &streamv1.TriggerSchemaRuntimeValues{
			Clusters:       snap.RuntimeValues.Clusters,
			Namespaces:     snap.RuntimeValues.Namespaces,
			Applications:   snap.RuntimeValues.Applications,
			MetricNames:    snap.RuntimeValues.MetricNames,
			Reasons:        snap.RuntimeValues.Reasons,
			LabelKeys:      snap.RuntimeValues.LabelKeys,
			AnnotationKeys: snap.RuntimeValues.AnnotationKeys,
			Sources:        snap.RuntimeValues.Sources,
			Kinds:          snap.RuntimeValues.Kinds,
		},
		RefreshedAtMs: streamTimeMs(snap.RefreshedAt),
	}
}

func streamResolvedKindsToProto(in []stream.ResolvedKindStatus) []*streamv1.ResolvedTriggerKind {
	if len(in) == 0 {
		return nil
	}
	out := make([]*streamv1.ResolvedTriggerKind, 0, len(in))
	for i := range in {
		out = append(out, &streamv1.ResolvedTriggerKind{
			Kind:           in[i].Kind,
			ApiVersion:     in[i].APIVersion,
			Resource:       in[i].Resource,
			Category:       in[i].Category,
			FoundInCluster: in[i].FoundInCluster,
			DynamicWatch:   in[i].DynamicWatch,
		})
	}
	return out
}

func savedQueryFilterToProto(f *stream.SavedQueryFilter) *streamv1.StreamFilter {
	if f == nil {
		return nil
	}
	out := &streamv1.StreamFilter{
		Clusters:          append([]string(nil), f.Clusters...),
		Namespaces:        append([]string(nil), f.Namespaces...),
		ExcludeNamespaces: append([]string(nil), f.ExcludeNamespaces...),
		Applications:      append([]string(nil), f.Applications...),
		Kinds:             append([]string(nil), f.Kinds...),
		ApiVersions:       append([]string(nil), f.APIVersions...),
		ApiGroups:         append([]string(nil), f.APIGroups...),
		Reasons:           append([]string(nil), f.Reasons...),
		MinSeverity:       streamSeverityToProto(f.MinSeverity),
		Search:            f.Search,
		WindowSeconds:     f.WindowSeconds,
	}
	if len(f.LabelSelector) > 0 {
		out.LabelSelector = maps.Clone(f.LabelSelector)
	}
	for _, sig := range f.Signals {
		if ps := streamSignalToProto(stream.SignalKind(sig)); ps != streamv1.StreamSignalKind_STREAM_SIGNAL_KIND_UNSPECIFIED {
			out.Signals = append(out.Signals, ps)
		}
	}
	for _, w := range f.WireEncodings {
		if pw := streamWireToProto(stream.WireEncoding(w)); pw != streamv1.StreamWireEncoding_STREAM_WIRE_ENCODING_UNSPECIFIED {
			out.WireEncodings = append(out.WireEncodings, pw)
		}
	}
	return out
}

func streamSavedQueryToProto(q *stream.SavedStreamQuery) *streamv1.SavedStreamQuery {
	if q == nil {
		return nil
	}
	return &streamv1.SavedStreamQuery{
		Id:               q.ID,
		Name:             q.Name,
		Description:      q.Description,
		Tags:             append([]string(nil), q.Tags...),
		Pinned:           q.Pinned,
		WatchBackground:  q.WatchBackground,
		Filter:           savedQueryFilterToProto(&q.Filter),
		HotWindowSeconds: q.HotWindowSeconds,
		CreatedBy:        q.CreatedBy,
		CreatedAtMs:      streamTimeMs(q.CreatedAt),
		UpdatedAtMs:      streamTimeMs(q.UpdatedAt),
		LastUsedAtMs:     streamTimeMs(q.LastUsedAt),
		UseCount:         q.UseCount,
	}
}

func protoToSavedQuery(pq *streamv1.SavedStreamQuery) stream.SavedStreamQuery {
	if pq == nil {
		return stream.SavedStreamQuery{}
	}
	f := protoFilterToStream(pq.GetFilter())
	return stream.SavedStreamQuery{
		ID:               strings.TrimSpace(pq.GetId()),
		Name:             strings.TrimSpace(pq.GetName()),
		Description:      strings.TrimSpace(pq.GetDescription()),
		Tags:             append([]string(nil), pq.GetTags()...),
		Pinned:           pq.GetPinned(),
		WatchBackground:  pq.GetWatchBackground(),
		Filter:           stream.SavedQueryFilterFromFilter(&f),
		HotWindowSeconds: pq.GetHotWindowSeconds(),
		CreatedBy:        strings.TrimSpace(pq.GetCreatedBy()),
	}
}
