package shorted

import (
	"bytes"
	"encoding/json"
	"errors"
	"maps"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/benebsworth/paprika/internal/dataframe"
)

const housingCrawlAdminPath = "/api/admin/housing-crawl"

var housingOperationNames = []string{
	"admin_housing_rigs",
	"admin_housing_queue",
	"admin_housing_coverage",
	"admin_housing_ingest",
	"admin_housing_sources",
}

var (
	housingRigID   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,99}$`)
	housingVersion = regexp.MustCompile(`^\d{1,4}(?:\.\d{1,4}){1,3}(?:-[A-Za-z0-9.]{1,24})?$`)
	housingState   = regexp.MustCompile(`^[A-Z]{2,3}$`)
)

// housingTime validates the canonical RFC3339 timestamp during response
// decoding, before operation selection, row limits or projections can hide it.
// Null and the canonical empty optional value both remain unknown.
type housingTime string

func (t *housingTime) UnmarshalJSON(raw []byte) error {
	trimmed := bytes.TrimSpace(raw)
	if bytes.Equal(trimmed, []byte("null")) {
		*t = ""
		return nil
	}
	var value string
	if json.Unmarshal(trimmed, &value) != nil {
		return errors.New("shorted housing timestamp is not a string")
	}
	if value != "" {
		if _, err := time.Parse(time.RFC3339Nano, value); err != nil {
			return errors.New("shorted housing timestamp is invalid")
		}
	}
	*t = housingTime(value)
	return nil
}

// housingResponse mirrors Shorted's canonical housingcrawlstatus.Output. The
// connector decodes the whole closed schema but projects only explicit scalar
// columns; notes, source details, collector text, alarms and schedules never
// become dashboard instructions or records.
//
//nolint:tagliatelle // Canonical Shorted housing status JSON deliberately uses snake_case.
type housingResponse struct {
	GeneratedAt housingTime       `json:"generated_at"`
	Complete    *bool             `json:"complete"`
	Sources     []housingSource   `json:"sources"`
	Notes       []string          `json:"notes"`
	Rigs        *[]housingRig     `json:"rigs"`
	Queue       *housingQueue     `json:"queue"`
	Coverage    *housingCoverage  `json:"coverage"`
	Ingest      *housingIngest    `json:"ingest"`
	Schedules   []housingSchedule `json:"schedules"`
}

type housingSource struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	Detail string `json:"detail"`
}

//nolint:tagliatelle // Canonical Shorted housing status JSON deliberately uses snake_case.
type housingRig struct {
	ID              string            `json:"rig_id"`
	Version         string            `json:"version"`
	Liveness        string            `json:"liveness"`
	LastHeartbeatAt housingTime       `json:"last_heartbeat_at"`
	ServerTime      housingTime       `json:"server_time"`
	State           string            `json:"state"`
	Collector       *housingCollector `json:"collector"`
	Env             housingRigEnv     `json:"env"`
	DrainEnabled    *bool             `json:"drain_enabled"`
	DrainHold       string            `json:"drain_hold"`
	DrainNextRunAt  housingTime       `json:"drain_next_run_at"`
	DrainRetryAt    housingTime       `json:"drain_retry_at"`
	LastDrain       *housingDrain     `json:"last_drain"`
	InFlight        *housingInFlight  `json:"in_flight"`
	Portals         []housingPortal   `json:"portals"`
	PortalsState    string            `json:"portals_state"`
	Alarm           map[string]string `json:"alarm"`
	Ingest          housingRigIngest  `json:"ingest"`
}

type housingCollector struct {
	Revision string `json:"revision"`
	Modified *bool  `json:"modified"`
	Drift    string `json:"drift"`
}

type housingRigEnv struct {
	Chrome string `json:"chrome"`
	Driver string `json:"driver"`
}

//nolint:tagliatelle // Canonical Shorted housing status JSON deliberately uses snake_case.
type housingDrain struct {
	Outcome    string         `json:"outcome"`
	ExitCode   *int64         `json:"exit_code"`
	FinishedAt housingTime    `json:"finished_at"`
	DryRun     *bool          `json:"dry_run"`
	Counts     *housingCounts `json:"counts"`
}

//nolint:tagliatelle // Canonical Shorted housing status JSON deliberately uses snake_case.
type housingInFlight struct {
	Job            string         `json:"job"`
	Phase          string         `json:"phase"`
	Round          *int64         `json:"round"`
	LastProgressAt housingTime    `json:"last_progress_at"`
	Counts         *housingCounts `json:"counts"`
}

type housingCounts struct {
	Claimed   *int64 `json:"claimed"`
	Succeeded *int64 `json:"succeeded"`
	Failed    *int64 `json:"failed"`
	Deferred  *int64 `json:"deferred"`
	Blocked   *int64 `json:"blocked"`
	Listings  *int64 `json:"listings"`
}

//nolint:tagliatelle // Canonical Shorted housing status JSON deliberately uses snake_case.
type housingPortal struct {
	Source             string      `json:"source"`
	State              string      `json:"state"`
	Status             string      `json:"status"`
	Blocked            *bool       `json:"blocked"`
	ConsecutiveBlocked *int64      `json:"consecutive_blocked"`
	BackoffSeconds     *int64      `json:"backoff_seconds"`
	OpenUntil          housingTime `json:"open_until"`
	UpdatedAt          housingTime `json:"updated_at"`
}

//nolint:tagliatelle // Canonical Shorted housing status JSON deliberately uses snake_case.
type housingRigIngest struct {
	Probe         string      `json:"probe"`
	LastOKAt      housingTime `json:"last_ok_at"`
	LastErrorCode string      `json:"last_error_code"`
}

//nolint:tagliatelle // Canonical Shorted housing status JSON deliberately uses snake_case.
type housingQueue struct {
	Measure        string              `json:"measure"`
	CurrentCatalog *bool               `json:"current_catalog"`
	Cells          []housingQueueCount `json:"by_status_source"`
}

type housingQueueCount struct {
	Status string `json:"status"`
	Source string `json:"source"`
	Count  *int64 `json:"count"`
}

//nolint:tagliatelle // Canonical Shorted housing status JSON deliberately uses snake_case.
type housingCoverage struct {
	ObservedAt         housingTime            `json:"observed_at"`
	TTLHours           *float64               `json:"ttl_hours"`
	CatalogTotal       *int64                 `json:"catalog_total"`
	Observed           *int64                 `json:"observed"`
	NeverObserved      *int64                 `json:"never_observed"`
	Fresh              *int64                 `json:"fresh"`
	Stale              *int64                 `json:"stale"`
	FreshestAgeSeconds *int64                 `json:"freshest_age_seconds"`
	MedianAgeSeconds   *int64                 `json:"median_age_seconds"`
	OldestAgeSeconds   *int64                 `json:"oldest_age_seconds"`
	ByState            []housingStateCoverage `json:"by_state"`
}

//nolint:tagliatelle // Canonical Shorted housing status JSON deliberately uses snake_case.
type housingStateCoverage struct {
	State         string `json:"state"`
	CatalogTotal  *int64 `json:"catalog_total"`
	Observed      *int64 `json:"observed"`
	NeverObserved *int64 `json:"never_observed"`
	Fresh         *int64 `json:"fresh"`
	Stale         *int64 `json:"stale"`
}

//nolint:tagliatelle // Canonical Shorted housing status JSON deliberately uses snake_case.
type housingIngest struct {
	DispatchOpen              *int64               `json:"dispatch_open"`
	DispatchExpiringWithin24h *int64               `json:"dispatch_expiring_within_24h"`
	DispatchExpired           *int64               `json:"dispatch_expired"`
	ReceiptsLastHour          *[]housingReceipt    `json:"receipts_last_1h"`
	ReceiptsLast24h           *[]housingReceipt    `json:"receipts_last_24h"`
	QuarantineLast24h         *[]housingQuarantine `json:"quarantine_last_24h"`
	LatestAcceptedReceiptAt   *housingTime         `json:"latest_accepted_receipt_at"`
	FinalizeWatermark         *housingTime         `json:"finalize_watermark"`
	FinalizeUpdatedAt         *housingTime         `json:"finalize_updated_at"`
}

//nolint:tagliatelle // Canonical Shorted housing status JSON deliberately uses snake_case.
type housingReceipt struct {
	Source        string `json:"source"`
	AppliedStatus string `json:"applied_status"`
	Count         *int64 `json:"count"`
}

type housingQuarantine struct {
	Reason string `json:"reason"`
	Count  *int64 `json:"count"`
}

//nolint:tagliatelle // Canonical Shorted housing status JSON deliberately uses snake_case.
type housingSchedule struct {
	Name          string      `json:"name"`
	State         string      `json:"state"`
	ScheduleHuman string      `json:"schedule_human"`
	LastAttemptAt housingTime `json:"last_attempt_at"`
	LastStatus    string      `json:"last_status"`
}

func housingOperation(name string) bool {
	return slices.Contains(housingOperationNames, name)
}

func addHousingOperations(ops map[string]operation) {
	for _, name := range housingOperationNames {
		op := operation{path: housingCrawlAdminPath, admin: true}
		switch name {
		case "admin_housing_rigs":
			op.fields = housingFields(
				"rig_id:string", "version:string", "liveness:string", "last_heartbeat_at:timestamp", "server_time:timestamp", "state:string",
				"drain_enabled:boolean", "drain_hold:string", "drain_next_run_at:timestamp", "drain_retry_at:timestamp",
				"last_drain_outcome:string", "last_drain_exit_code:number", "last_drain_finished_at:timestamp", "last_drain_dry_run:boolean",
				"last_drain_claimed:number", "last_drain_succeeded:number", "last_drain_failed:number", "last_drain_deferred:number", "last_drain_blocked:number", "last_drain_listings:number",
				"in_flight_job:string", "in_flight_phase:string", "in_flight_round:number", "last_progress_at:timestamp",
				"in_flight_claimed:number", "in_flight_succeeded:number", "in_flight_failed:number", "in_flight_deferred:number", "in_flight_blocked:number", "in_flight_listings:number",
				"chrome_state:string", "driver_state:string", "portals_state:string",
				"portal_source:string", "portal_state:string", "portal_status:string", "portal_blocked:boolean", "portal_consecutive_blocked:number", "portal_backoff_seconds:number:s", "portal_open_until:timestamp", "portal_updated_at:timestamp",
				"ingest_probe:string", "ingest_last_ok_at:timestamp", "ingest_last_error_code:string",
			)
		case "admin_housing_queue":
			op.fields = housingFields("measure:string", "current_catalog:boolean", "status:string", "source:string", "count:number")
		case "admin_housing_coverage":
			op.fields = housingFields(
				"scope:string", "state:string", "observed_at:timestamp", "ttl_hours:number:h", "catalog_total:number", "observed:number", "never_observed:number", "fresh:number", "stale:number",
				"freshest_age_seconds:number:s", "median_age_seconds:number:s", "oldest_age_seconds:number:s",
			)
		case "admin_housing_ingest":
			op.fields = housingFields(
				"record_type:string", "window:string", "dispatch_open:number", "dispatch_expiring_within_24h:number", "dispatch_expired:number",
				"latest_accepted_receipt_at:timestamp", "finalize_watermark:timestamp", "finalize_updated_at:timestamp",
				"receipt_source:string", "applied_status:string", "receipt_count:number", "quarantine_reason:string", "quarantine_count:number", "evidence:string",
			)
		case "admin_housing_sources":
			op.fields = housingFields("source:string")
		}
		ops[name] = op
	}
}

func housingFields(specs ...string) []field {
	base := make([]string, 0, 4+len(specs))
	base = append(base, "generated_at:timestamp", "complete:boolean", "section_status:string", "source_status:string")
	return fields(append(base, specs...)...)
}

func decodeHousingFrame(raw []byte, q *query, op *operation, limit int) (dataframe.Frame, error) {
	var response housingResponse
	if decodeStrict(raw, &response) != nil || exactHousingKeys(raw, &response) != nil || validateHousingResponse(&response) != nil {
		return dataframe.Frame{}, errors.New("shorted housing response is invalid")
	}
	b := frameBuilder{frame: dataframe.Frame{Columns: make([]dataframe.Column, 0, len(op.fields)), Rows: make([][]any, 0)}, limit: limit}
	for _, f := range op.fields {
		b.frame.Columns = append(b.frame.Columns, f.Column)
	}
	var err error
	switch q.Operation {
	case "admin_housing_rigs":
		err = b.housingRigs(&response)
	case "admin_housing_queue":
		err = b.housingQueue(&response)
	case "admin_housing_coverage":
		err = b.housingCoverage(&response)
	case "admin_housing_ingest":
		err = b.housingIngest(&response)
	case "admin_housing_sources":
		err = b.housingSources(&response)
	}
	return b.frame, err
}

// exactHousingKeys complements encoding/json's case-insensitive field matching:
// only the DTO's exact wire keys are legal at every object depth. decodeStrict
// has already rejected exact and case-folded logical duplicate keys, so the
// RawMessage maps used here cannot conceal a last-value-wins duplicate.
func exactHousingKeys(raw []byte, response *housingResponse) error {
	return exactJSONKeys(raw, reflect.TypeOf(response))
}

func exactJSONKeys(raw []byte, typ reflect.Type) error {
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return nil
	}
	for typ.Kind() == reflect.Pointer {
		typ = typ.Elem()
	}
	kind := typ.Kind()
	if kind == reflect.Struct {
		return exactJSONObjectKeys(raw, typ)
	}
	if kind == reflect.Slice || kind == reflect.Array {
		return exactJSONArrayKeys(raw, typ.Elem())
	}
	if kind == reflect.Map {
		return exactJSONMapKeys(raw, typ)
	}
	return nil
}

func exactJSONObjectKeys(raw []byte, typ reflect.Type) error {
	var object map[string]json.RawMessage
	if json.Unmarshal(raw, &object) != nil {
		return errors.New("shorted housing object is invalid")
	}
	allowed := make(map[string]reflect.Type, typ.NumField())
	for i := 0; i < typ.NumField(); i++ {
		field := typ.Field(i)
		name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
		if name == "-" {
			continue
		}
		if name == "" {
			name = field.Name
		}
		allowed[name] = field.Type
	}
	for key, value := range object {
		fieldType, ok := allowed[key]
		if !ok {
			return errors.New("shorted housing object contains an unsupported property")
		}
		if err := exactJSONKeys(value, fieldType); err != nil {
			return err
		}
	}
	return nil
}

func exactJSONArrayKeys(raw []byte, elementType reflect.Type) error {
	var values []json.RawMessage
	if json.Unmarshal(raw, &values) != nil {
		return errors.New("shorted housing array is invalid")
	}
	for _, value := range values {
		if err := exactJSONKeys(value, elementType); err != nil {
			return err
		}
	}
	return nil
}

func exactJSONMapKeys(raw []byte, typ reflect.Type) error {
	var object map[string]json.RawMessage
	if typ.Key().Kind() != reflect.String || json.Unmarshal(raw, &object) != nil {
		return errors.New("shorted housing map is invalid")
	}
	for _, value := range object {
		if err := exactJSONKeys(value, typ.Elem()); err != nil {
			return err
		}
	}
	return nil
}

func validateHousingResponse(response *housingResponse) error {
	if !validHousingEnvelope(response) {
		return errors.New("shorted housing envelope is invalid")
	}
	if !validHousingSources(response.Sources) {
		return errors.New("shorted housing source vocabulary is invalid")
	}
	if !validHousingRigs(response.Rigs) {
		return errors.New("shorted housing rig is invalid")
	}
	if response.Queue != nil && !validHousingQueue(response.Queue) {
		return errors.New("shorted housing queue is invalid")
	}
	if !validHousingCoverage(response.Coverage) {
		return errors.New("shorted housing state is invalid")
	}
	if response.Ingest != nil && !validHousingIngest(response.Ingest) {
		return errors.New("shorted housing ingest evidence is invalid")
	}
	return nil
}

func validHousingEnvelope(response *housingResponse) bool {
	if response.GeneratedAt == "" || response.Complete == nil {
		return false
	}
	_, err := time.Parse(time.RFC3339Nano, string(response.GeneratedAt))
	return err == nil
}

func validHousingSources(sources []housingSource) bool {
	required := map[string]bool{"brandbrain_rigs": false, "brandbrain_queue": false, "shorted_db": false, "house_price_collector_schedules": false}
	if len(sources) != len(required) {
		return false
	}
	for _, source := range sources {
		seen, ok := required[source.Name]
		if !ok || seen || !slices.Contains([]string{"available", "degraded", "unconfigured", "unknown"}, source.Status) {
			return false
		}
		required[source.Name] = true
	}
	return true
}

func validHousingCoverage(coverage *housingCoverage) bool {
	if coverage == nil {
		return true
	}
	for _, state := range coverage.ByState {
		if !housingState.MatchString(state.State) {
			return false
		}
	}
	return true
}

func validHousingRigs(rigs *[]housingRig) bool {
	if rigs == nil {
		return true
	}
	for i := range *rigs {
		if !validHousingRig(&(*rigs)[i]) {
			return false
		}
	}
	return true
}

func validHousingRig(rig *housingRig) bool {
	return validHousingRigIdentity(rig) && validHousingRigClosedValues(rig) && validHousingPortals(rig.Portals)
}

func validHousingRigIdentity(rig *housingRig) bool {
	return housingRigID.MatchString(rig.ID) && (rig.Version == "" || housingVersion.MatchString(rig.Version))
}

func validHousingRigClosedValues(rig *housingRig) bool {
	closed := []string{rig.Liveness, rig.State, rig.DrainHold, rig.PortalsState, rig.Env.Chrome, rig.Env.Driver, rig.Ingest.Probe, rig.Ingest.LastErrorCode}
	if rig.LastDrain != nil {
		closed = append(closed, rig.LastDrain.Outcome)
	}
	if rig.InFlight != nil {
		closed = append(closed, rig.InFlight.Job, rig.InFlight.Phase)
	}
	for _, value := range closed {
		if value != "" && !fieldFilter.MatchString(value) {
			return false
		}
	}
	return true
}

func validHousingPortals(portals []housingPortal) bool {
	for _, portal := range portals {
		for _, value := range []string{portal.Source, portal.State, portal.Status} {
			if value == "" || !fieldFilter.MatchString(value) {
				return false
			}
		}
	}
	return true
}

func validHousingQueue(queue *housingQueue) bool {
	if queue.Measure != "queue_rows" || queue.CurrentCatalog == nil || *queue.CurrentCatalog {
		return false
	}
	for _, cell := range queue.Cells {
		if !slices.Contains([]string{"pending", "in_progress", "succeeded", "failed", "other"}, cell.Status) || !fieldFilter.MatchString(cell.Source) {
			return false
		}
	}
	return true
}

func validHousingIngest(ingest *housingIngest) bool {
	for _, receipts := range []*[]housingReceipt{ingest.ReceiptsLastHour, ingest.ReceiptsLast24h} {
		if receipts == nil {
			continue
		}
		for _, receipt := range *receipts {
			if !fieldFilter.MatchString(receipt.Source) || !slices.Contains([]string{"complete", "partial", "blocked"}, receipt.AppliedStatus) {
				return false
			}
		}
	}
	if ingest.QuarantineLast24h != nil {
		for _, quarantine := range *ingest.QuarantineLast24h {
			if !fieldFilter.MatchString(quarantine.Reason) {
				return false
			}
		}
	}
	return true
}

func (b *frameBuilder) housingBase(response *housingResponse, sectionStatus, sourceName string) map[string]any {
	sourceStatus := "unknown"
	for _, source := range response.Sources {
		if source.Name == sourceName {
			sourceStatus = source.Status
		}
	}
	return map[string]any{"generated_at": string(response.GeneratedAt), "complete": *response.Complete, "section_status": sectionStatus, "source_status": sourceStatus}
}

func housingText[T ~string](value T) any {
	if value == "" {
		return nil
	}
	return string(value)
}

func housingTimestamp(value *housingTime) any {
	if value == nil {
		return nil
	}
	return string(*value)
}

func housingBool(value *bool) any {
	if value == nil {
		return nil
	}
	return *value
}

func housingInt(value *int64) any {
	if value == nil {
		return nil
	}
	return json.Number(strconv.FormatInt(*value, 10))
}

func housingFloat(value *float64) any {
	if value == nil {
		return nil
	}
	return *value
}

func addHousingCounts(row map[string]any, prefix string, counts *housingCounts) {
	if counts == nil {
		return
	}
	row[prefix+"claimed"] = housingInt(counts.Claimed)
	row[prefix+"succeeded"] = housingInt(counts.Succeeded)
	row[prefix+"failed"] = housingInt(counts.Failed)
	row[prefix+"deferred"] = housingInt(counts.Deferred)
	row[prefix+"blocked"] = housingInt(counts.Blocked)
	row[prefix+"listings"] = housingInt(counts.Listings)
}

func (b *frameBuilder) housingRigs(response *housingResponse) error {
	if response.Rigs == nil {
		return b.add(b.housingBase(response, "unknown", "brandbrain_rigs"))
	}
	if len(*response.Rigs) == 0 {
		return b.add(b.housingBase(response, "available", "brandbrain_rigs"))
	}
	for i := range *response.Rigs {
		rig := &(*response.Rigs)[i]
		row := b.housingBase(response, "available", "brandbrain_rigs")
		row["rig_id"] = rig.ID
		row["version"] = housingText(rig.Version)
		row["liveness"] = housingText(rig.Liveness)
		row["last_heartbeat_at"] = housingText(rig.LastHeartbeatAt)
		row["server_time"] = housingText(rig.ServerTime)
		row["state"] = housingText(rig.State)
		row["drain_enabled"] = housingBool(rig.DrainEnabled)
		row["drain_hold"] = housingText(rig.DrainHold)
		row["drain_next_run_at"] = housingText(rig.DrainNextRunAt)
		row["drain_retry_at"] = housingText(rig.DrainRetryAt)
		if rig.LastDrain != nil {
			row["last_drain_outcome"] = housingText(rig.LastDrain.Outcome)
			row["last_drain_exit_code"] = housingInt(rig.LastDrain.ExitCode)
			row["last_drain_finished_at"] = housingText(rig.LastDrain.FinishedAt)
			row["last_drain_dry_run"] = housingBool(rig.LastDrain.DryRun)
			addHousingCounts(row, "last_drain_", rig.LastDrain.Counts)
		}
		if rig.InFlight != nil {
			row["in_flight_job"] = housingText(rig.InFlight.Job)
			row["in_flight_phase"] = housingText(rig.InFlight.Phase)
			row["in_flight_round"] = housingInt(rig.InFlight.Round)
			row["last_progress_at"] = housingText(rig.InFlight.LastProgressAt)
			addHousingCounts(row, "in_flight_", rig.InFlight.Counts)
		}
		row["chrome_state"] = housingText(rig.Env.Chrome)
		row["driver_state"] = housingText(rig.Env.Driver)
		row["portals_state"] = housingText(rig.PortalsState)
		row["ingest_probe"] = housingText(rig.Ingest.Probe)
		row["ingest_last_ok_at"] = housingText(rig.Ingest.LastOKAt)
		row["ingest_last_error_code"] = housingText(rig.Ingest.LastErrorCode)
		if len(rig.Portals) == 0 {
			if err := b.add(row); err != nil {
				return err
			}
			continue
		}
		for _, portal := range rig.Portals {
			portalRow := maps.Clone(row)
			portalRow["portal_source"] = portal.Source
			portalRow["portal_state"] = portal.State
			portalRow["portal_status"] = portal.Status
			portalRow["portal_blocked"] = housingBool(portal.Blocked)
			portalRow["portal_consecutive_blocked"] = housingInt(portal.ConsecutiveBlocked)
			portalRow["portal_backoff_seconds"] = housingInt(portal.BackoffSeconds)
			portalRow["portal_open_until"] = housingText(portal.OpenUntil)
			portalRow["portal_updated_at"] = housingText(portal.UpdatedAt)
			if err := b.add(portalRow); err != nil {
				return err
			}
		}
	}
	return nil
}

func (b *frameBuilder) housingQueue(response *housingResponse) error {
	if response.Queue == nil {
		return b.add(b.housingBase(response, "unknown", "brandbrain_queue"))
	}
	base := b.housingBase(response, "available", "brandbrain_queue")
	base["measure"] = response.Queue.Measure
	base["current_catalog"] = *response.Queue.CurrentCatalog
	if len(response.Queue.Cells) == 0 {
		return b.add(base)
	}
	for _, cell := range response.Queue.Cells {
		row := maps.Clone(base)
		row["status"] = cell.Status
		row["source"] = cell.Source
		row["count"] = housingInt(cell.Count)
		if err := b.add(row); err != nil {
			return err
		}
	}
	return nil
}

func (b *frameBuilder) housingCoverage(response *housingResponse) error {
	if response.Coverage == nil {
		return b.add(b.housingBase(response, "unknown", "shorted_db"))
	}
	coverage := response.Coverage
	overall := b.housingBase(response, "available", "shorted_db")
	overall["scope"] = "overall"
	overall["observed_at"] = housingText(coverage.ObservedAt)
	overall["ttl_hours"] = housingFloat(coverage.TTLHours)
	overall["catalog_total"] = housingInt(coverage.CatalogTotal)
	overall["observed"] = housingInt(coverage.Observed)
	overall["never_observed"] = housingInt(coverage.NeverObserved)
	overall["fresh"] = housingInt(coverage.Fresh)
	overall["stale"] = housingInt(coverage.Stale)
	overall["freshest_age_seconds"] = housingInt(coverage.FreshestAgeSeconds)
	overall["median_age_seconds"] = housingInt(coverage.MedianAgeSeconds)
	overall["oldest_age_seconds"] = housingInt(coverage.OldestAgeSeconds)
	if err := b.add(overall); err != nil {
		return err
	}
	for _, state := range coverage.ByState {
		row := maps.Clone(overall)
		row["scope"] = "state"
		row["state"] = state.State
		row["catalog_total"] = housingInt(state.CatalogTotal)
		row["observed"] = housingInt(state.Observed)
		row["never_observed"] = housingInt(state.NeverObserved)
		row["fresh"] = housingInt(state.Fresh)
		row["stale"] = housingInt(state.Stale)
		row["freshest_age_seconds"] = nil
		row["median_age_seconds"] = nil
		row["oldest_age_seconds"] = nil
		if err := b.add(row); err != nil {
			return err
		}
	}
	return nil
}

func (b *frameBuilder) housingIngest(response *housingResponse) error {
	if response.Ingest == nil {
		row := b.housingBase(response, "unknown", "shorted_db")
		row["evidence"] = "Ingest unavailable"
		return b.add(row)
	}
	ingest := response.Ingest
	summary := b.housingBase(response, "available", "shorted_db")
	summary["record_type"] = "summary"
	summary["evidence"] = "Summary"
	summary["dispatch_open"] = housingInt(ingest.DispatchOpen)
	summary["dispatch_expiring_within_24h"] = housingInt(ingest.DispatchExpiringWithin24h)
	summary["dispatch_expired"] = housingInt(ingest.DispatchExpired)
	summary["latest_accepted_receipt_at"] = housingTimestamp(ingest.LatestAcceptedReceiptAt)
	summary["finalize_watermark"] = housingTimestamp(ingest.FinalizeWatermark)
	summary["finalize_updated_at"] = housingTimestamp(ingest.FinalizeUpdatedAt)
	if err := b.add(summary); err != nil {
		return err
	}
	for _, window := range []struct {
		name     string
		receipts *[]housingReceipt
	}{
		{name: "1h", receipts: ingest.ReceiptsLastHour},
		{name: "24h", receipts: ingest.ReceiptsLast24h},
	} {
		if err := b.housingReceiptWindow(response, window.name, window.receipts); err != nil {
			return err
		}
	}
	return b.housingQuarantine(response, ingest.QuarantineLast24h)
}

func (b *frameBuilder) housingReceiptWindow(response *housingResponse, window string, receipts *[]housingReceipt) error {
	status := "available"
	if receipts == nil {
		status = "unknown"
	}
	base := b.housingBase(response, status, "shorted_db")
	base["record_type"] = "receipt"
	base["window"] = window
	base["evidence"] = window + " empty"
	if receipts == nil {
		base["evidence"] = window + " unavailable"
	}
	if receipts == nil || len(*receipts) == 0 {
		return b.add(base)
	}
	for _, receipt := range *receipts {
		row := maps.Clone(base)
		row["evidence"] = window + " " + receipt.Source + " " + receipt.AppliedStatus
		row["receipt_source"] = receipt.Source
		row["applied_status"] = receipt.AppliedStatus
		row["receipt_count"] = housingInt(receipt.Count)
		if err := b.add(row); err != nil {
			return err
		}
	}
	return nil
}

func (b *frameBuilder) housingQuarantine(response *housingResponse, quarantine *[]housingQuarantine) error {
	status := "available"
	if quarantine == nil {
		status = "unknown"
	}
	base := b.housingBase(response, status, "shorted_db")
	base["record_type"] = "quarantine"
	base["window"] = "24h"
	base["evidence"] = "No quarantine"
	if quarantine == nil {
		base["evidence"] = "Quarantine unknown"
	}
	if quarantine == nil || len(*quarantine) == 0 {
		return b.add(base)
	}
	for _, reason := range *quarantine {
		row := maps.Clone(base)
		row["evidence"] = reason.Reason
		row["quarantine_reason"] = reason.Reason
		row["quarantine_count"] = housingInt(reason.Count)
		if err := b.add(row); err != nil {
			return err
		}
	}
	return nil
}

func (b *frameBuilder) housingSources(response *housingResponse) error {
	for _, source := range response.Sources {
		row := b.housingBase(response, "available", source.Name)
		row["source"] = source.Name
		if err := b.add(row); err != nil {
			return err
		}
	}
	return nil
}
