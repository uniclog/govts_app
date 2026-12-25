package network

import (
	"errors"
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
