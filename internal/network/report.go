package network

import (
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/hpke"
	"crypto/rand"
	"encoding/json"
	"net/netip"
	"regexp"
	"time"
)

const (
	labelSurvey = "sono-survey-v1"
	labelReport = "sono-report-v1"

	// SurveyTTL is how long a survey may travel.
	SurveyTTL = time.Minute

	// A report is much larger than other records. Encrypted and put into a
	// message, it must still fit into one frame.
	maxReportBody   = 24 << 10
	maxSealedReport = 40 << 10

	MaxReportLinks  = 100
	MaxReportRoutes = 100
	maxReportTrees  = 3
	maxReportValues = 100
)

// bodyLimit bounds a signed body before it is decoded.
func bodyLimit(label string) int {
	switch label {
	case labelReport:
		return maxReportBody
	case labelMessage:
		return maxMessageBody
	}
	return MaxRecordBody
}

// Survey is the request of a root, whose owner looks after the network, to
// tell how the servers are connected.
type Survey struct {
	Root ID `json:"root"`
	// Enc is the key the reports are encrypted with. The servers that pass
	// them on, and those who repeat an old survey, cannot read them.
	Enc    EncKey `json:"enc"`
	Issued int64  `json:"issued"`
}

func (s Survey) check(now time.Time) error {
	if s.Enc == (EncKey{}) {
		return invalid("no key for the reports")
	}
	return checkPeriod(s.Issued, s.Issued+(SurveyTTL+ClockSkew).Milliseconds(), SurveyTTL+ClockSkew, now)
}

// SignSurvey signs a survey. Root is taken from the key.
func SignSurvey(key ed25519.PrivateKey, record Survey, now time.Time) (Signed, error) {
	return signRecord(labelSurvey, key, record, func(r *Survey, id ID) { r.Root = id }, now)
}

// OpenSurvey checks a survey. Whether the signer is a root is for the caller
// to decide.
func OpenSurvey(signed Signed, now time.Time) (Survey, error) {
	return openRecord(labelSurvey, signed, func(r *Survey) ID { return r.Root }, now)
}

// Report is what a server tells about itself and its connections. It says
// nothing about users but their number.
type Report struct {
	ID ID `json:"id"`
	// Survey is the Issued of the survey it answers.
	Survey  int64            `json:"survey"`
	Started int64            `json:"started"`
	Version string           `json:"version"`
	Roles   []Role           `json:"roles"`
	Addrs   []netip.AddrPort `json:"addrs"` // empty for a server behind NAT
	Links   []Link           `json:"links"`
	Trees   []TreePlace      `json:"trees"`
	Routes  []Route          `json:"routes"`
	// Now holds values that go up and down, Total those that only grow while
	// the server runs. A new metric needs only a new name.
	Now   map[string]int64 `json:"now"`
	Total map[string]int64 `json:"total"`
	// Cut means that some links or routes did not fit.
	Cut bool `json:"cut,omitempty"`
}

// Link is a connection with another server.
type Link struct {
	To       ID   `json:"to"`
	Outgoing bool `json:"out,omitempty"`
	// Neighbour is false for a connection that searches do not use, Visit is
	// true for one that only hands messages over.
	Neighbour bool  `json:"near,omitempty"`
	Visit     bool  `json:"visit,omitempty"`
	Since     int64 `json:"since"`
	Weight    int   `json:"weight"`
	// Ping is the last one, in microseconds.
	Ping int64 `json:"ping"`
	// Messages and Frames count what was sent to the other side.
	Messages int64 `json:"messages"`
	Frames   int64 `json:"frames"`
}

// TreePlace is the place of a server in the tree of a root. Without a way to
// the root Path is empty.
type TreePlace struct {
	Root ID  `json:"root"`
	Cost int `json:"cost"`
	// Path goes from the root to this server.
	Path []ID `json:"path"`
}

// Route tells which neighbour leads to a server.
type Route struct {
	To  ID `json:"to"`
	Via ID `json:"via"`
}

var metricName = regexp.MustCompile(`^[a-z0-9._]{1,40}$`)

func (r Report) check(time.Time) error {
	if len(r.Version) > maxTypeName || len(r.Roles) > MaxServerRoles || len(r.Addrs) > MaxServerAddrs ||
		len(r.Links) > MaxReportLinks || len(r.Routes) > MaxReportRoutes || len(r.Trees) > maxReportTrees {
		return invalid("the report is too long")
	}
	for _, values := range []map[string]int64{r.Now, r.Total} {
		if len(values) > maxReportValues {
			return invalid("too many values")
		}
		for name := range values {
			if !metricName.MatchString(name) {
				return invalid("wrong name of a value")
			}
		}
	}
	return nil
}

// SealReport signs a report and encrypts it for the root. Whatever does not
// fit is left out: routes first, then links.
func SealReport(key ed25519.PrivateKey, survey Survey, report Report) ([]byte, error) {
	report.Survey = survey.Issued
	signed, err := signRecord(labelReport, key, report, func(r *Report, id ID) { r.ID = id }, time.Now())
	for err != nil && len(report.Routes)+len(report.Links) > 0 {
		report.Cut = true
		if len(report.Routes) > 0 {
			report.Routes = report.Routes[:len(report.Routes)/2]
		} else {
			report.Links = report.Links[:len(report.Links)/2]
		}
		signed, err = signRecord(labelReport, key, report, func(r *Report, id ID) { r.ID = id }, time.Now())
	}
	if err != nil {
		return nil, err
	}
	plaintext, err := encodeJSON(signed)
	if err != nil {
		return nil, err
	}
	enc, err := ecdh.X25519().NewPublicKey(survey.Enc[:])
	if err != nil {
		return nil, err
	}
	public, err := hpke.NewDHKEMPublicKey(enc)
	if err != nil {
		return nil, err
	}
	return hpke.Seal(public, hpke.HKDFSHA256(), hpke.ChaCha20Poly1305(), signedBytes(labelReport, survey.Root[:]), plaintext)
}

// CheckSealedReport is for the servers that pass a report on.
func CheckSealedReport(sealed []byte) error {
	if len(sealed) <= sealOverhead || len(sealed) > maxSealedReport {
		return invalid("wrong size of a report")
	}
	return nil
}

// SurveyKey opens the reports. A root makes a new one at every start.
type SurveyKey struct{ private *ecdh.PrivateKey }

func NewSurveyKey() (*SurveyKey, error) {
	private, err := ecdh.X25519().GenerateKey(rand.Reader)
	return &SurveyKey{private}, err
}

func (k *SurveyKey) Public() (enc EncKey) {
	copy(enc[:], k.private.PublicKey().Bytes())
	return enc
}

// Open decrypts a report and checks that it answers this survey.
func (k *SurveyKey) Open(survey Survey, sealed []byte) (Report, error) {
	if err := CheckSealedReport(sealed); err != nil {
		return Report{}, err
	}
	private, err := hpke.NewDHKEMPrivateKey(k.private)
	if err != nil {
		return Report{}, err
	}
	plaintext, err := hpke.Open(private, hpke.HKDFSHA256(), hpke.ChaCha20Poly1305(), signedBytes(labelReport, survey.Root[:]), sealed)
	if err != nil {
		return Report{}, ErrDecrypt
	}
	var signed Signed
	if err := json.Unmarshal(plaintext, &signed); err != nil {
		return Report{}, invalid("wrong envelope of a report")
	}
	report, err := openRecord(labelReport, signed, func(r *Report) ID { return r.ID }, time.Now())
	if err != nil {
		return Report{}, err
	}
	if report.Survey != survey.Issued {
		return Report{}, invalid("the report answers another survey")
	}
	return report, nil
}
