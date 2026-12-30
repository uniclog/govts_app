package network

import (
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"
)

func TestReport(t *testing.T) {
	now := time.Now()
	key, err := NewSurveyKey()
	if err != nil {
		t.Fatal(err)
	}
	root, server := serverKey(1), serverKey(2)
	signed, err := SignSurvey(root, Survey{Enc: key.Public(), Issued: now.UnixMilli()}, now)
	if err != nil {
		t.Fatal(err)
	}
	survey, err := OpenSurvey(signed, now)
	if err != nil || survey.Root != PublicID(root) {
		t.Fatalf("got %+v, %v", survey, err)
	}
	if _, err := OpenSurvey(signed, now.Add(SurveyTTL+ClockSkew)); !errors.Is(err, ErrExpired) {
		t.Errorf("an old survey: %v", err)
	}
	report := Report{Version: "1.0.0", Now: map[string]int64{"links": 2}}
	for i := range MaxReportLinks {
		report.Links = append(report.Links, Link{To: ID{byte(i), 1}, Neighbour: true, Since: now.UnixMilli(), Ping: 123456, Frames: 1 << 40, Messages: 1 << 40})
		report.Routes = append(report.Routes, Route{To: ID{byte(i), 2}, Via: ID{byte(i), 1}})
	}
	sealed, err := SealReport(server, survey, report)
	if err != nil {
		t.Fatal(err)
	}
	got, err := key.Open(survey, sealed)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != PublicID(server) || !got.Cut || len(got.Links) != MaxReportLinks || got.Now["links"] != 2 {
		t.Errorf("got %s with %d links, %d routes, cut %v", got.ID, len(got.Links), len(got.Routes), got.Cut)
	}
	later := survey
	later.Issued++
	if _, err := key.Open(later, sealed); !errors.Is(err, ErrInvalid) {
		t.Errorf("a report of another survey: %v", err)
	}
	other, _ := NewSurveyKey()
	if _, err := other.Open(survey, sealed); !errors.Is(err, ErrDecrypt) {
		t.Errorf("a stranger has read the report: %v", err)
	}
	if _, err := SealReport(server, survey, Report{Now: map[string]int64{"<b>": 1}}); !errors.Is(err, ErrInvalid) {
		t.Errorf("a wrong name: %v", err)
	}
}

func TestPanelReportFitsFrame(t *testing.T) {
	key, err := NewSurveyKey()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UnixMilli()
	survey := Survey{Root: PublicID(serverKey(1)), Enc: key.Public(), Issued: now, Clients: true}
	report := Report{Clients: &ClientChanges{Full: true}}
	for i := range MaxClientChanges {
		report.Clients.Changes = append(report.Clients.Changes, ClientStatus{Key: ID{1, byte(i)}, Until: now, Online: true})
	}
	for i := range MaxSessionEvents {
		report.Clients.Events = append(report.Clients.Events, SessionEvent{Key: ID{2, byte(i)}, Time: now, Sequence: int64(i + 1), Online: true})
	}
	for i := range MaxReportLinks {
		report.Links = append(report.Links, Link{To: ID{3, byte(i)}, Neighbour: true, Since: now, Ping: 123456, Frames: 1 << 40, Messages: 1 << 40})
	}
	sealed, err := SealReport(serverKey(2), survey, report)
	if err != nil {
		t.Fatal(err)
	}
	got, err := key.Open(survey, sealed)
	if err != nil || len(got.Clients.Changes) != MaxClientChanges || len(got.Clients.Events) != MaxSessionEvents {
		t.Fatalf("lost client data: %v", err)
	}
	survey.Clients = false
	if _, err := key.Open(survey, sealed); !errors.Is(err, ErrInvalid) {
		t.Fatal("accepted unsolicited client data")
	}
}

func TestPanelSurveyWithLegacyNode(t *testing.T) {
	// Nodes predating the directory read only these fields of a survey.
	type legacySurvey struct {
		Root   ID     `json:"root"`
		Enc    EncKey `json:"enc"`
		Issued int64  `json:"issued"`
	}
	now := time.Now()
	key, err := NewSurveyKey()
	if err != nil {
		t.Fatal(err)
	}
	request := Survey{Enc: key.Public(), Issued: now.UnixMilli(), Clients: true, After: now.Add(-time.Minute).UnixMilli(), Resume: map[ID]int64{{1}: 4}}
	signed, err := SignSurvey(serverKey(1), request, now)
	if err != nil {
		t.Fatal(err)
	}
	old, err := open(labelSurvey, signed, func(s *legacySurvey) ID { return s.Root })
	if err != nil {
		t.Fatal(err)
	}
	request.Root = old.Root
	reply, err := SealReport(serverKey(2), Survey{Root: old.Root, Issued: old.Issued, Enc: old.Enc}, Report{Now: map[string]int64{"users.online": 7}})
	if err != nil {
		t.Fatal(err)
	}
	got, err := key.Open(request, reply)
	if err != nil || got.Clients != nil || got.Now["users.online"] != 7 {
		t.Fatalf("legacy response: %+v, %v", got, err)
	}
}

func TestPanelReportWithMaximumMetrics(t *testing.T) {
	key, err := NewSurveyKey()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UnixMilli()
	survey := Survey{Root: PublicID(serverKey(1)), Enc: key.Public(), Issued: now, Clients: true, Resume: make(map[ID]int64)}
	for i := range MaxClientResets {
		survey.Resume[ID{1, byte(i)}] = math.MaxInt64
	}
	if _, err := SignSurvey(serverKey(1), survey, time.Now()); err != nil {
		t.Fatal(err)
	}
	report := Report{Clients: &ClientChanges{Full: true}, Now: map[string]int64{}, Total: map[string]int64{}}
	for i := range maxReportValues {
		name := fmt.Sprintf("%s%03d", strings.Repeat("x", 37), i)
		report.Now[name], report.Total[name] = math.MaxInt64, math.MaxInt64
		report.Clients.Changes = append(report.Clients.Changes, ClientStatus{Key: ID{1, byte(i)}, Online: true, Until: now})
	}
	for i := range MaxSessionEvents {
		report.Clients.Events = append(report.Clients.Events, SessionEvent{Key: ID{2, byte(i)}, Time: now, Sequence: int64(i + 1), Online: true})
	}
	sealed, err := SealReport(serverKey(2), survey, report)
	if err != nil {
		t.Fatal(err)
	}
	got, err := key.Open(survey, sealed)
	if err != nil || len(got.Total) != maxReportValues || got.Clients == nil || !got.Clients.More {
		t.Fatalf("expected a partial client batch with metrics: %v", err)
	}
}
