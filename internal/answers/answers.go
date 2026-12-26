// Package answers maps application-form labels to answers using ordered rules
// and a hard safety policy. It is the Go port of the shared policy in
// research/auto-apply/scripts/lib/answers.js.
//
// Safety policy (lessons from real misfills, do not weaken):
//   - Demographic, EEO and diversity questions are never auto-answered. Declining
//     to state pronouns is the only exception.
//   - When no option matches the intended answer the result is SKIP with a
//     warning; the evaluator never guesses.
//   - Never make positive claims that invite follow-ups: prior interviews,
//     referrals, "know anyone here", "<product> user" all answer No.
//   - Consent, SMS and marketing opt-ins never default to Yes.
//   - Yes/No groups use the plain Yes/No rules before any prose rule.
package answers

import (
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strings"
	"time"
)

// Actions a Decision can carry.
const (
	ActionAnswer = "ANSWER" // fill Answer in
	ActionSkip   = "SKIP"   // leave the field blank for a human
	ActionWarn   = "WARN"   // Answer is usable, but a human should review it
)

// Decision is the evaluator's verdict for one question.
type Decision struct {
	Answer string `json:"answer"`
	Action string `json:"action"`
	Rule   string `json:"rule"`
	Reason string `json:"reason"`
}

// Profile is the applicant data the rules read. Pointer booleans are optional;
// a missing value takes the documented default.
type Profile struct {
	Name           string `json:"name"`
	FirstName      string `json:"firstName"`
	LastName       string `json:"lastName"`
	PreferredName  string `json:"preferredName"`
	Email          string `json:"email"`
	Phone          string `json:"phone"`
	LinkedIn       string `json:"linkedin"`
	GitHub         string `json:"github"`
	Website        string `json:"website"`
	City           string `json:"city"`
	State          string `json:"state"`
	Zip            string `json:"zip"`
	AddressLine1   string `json:"addressLine1"`
	LocationFull   string `json:"locationFull"`
	CurrentEmpl    string `json:"currentEmployer"`
	CurrentTitle   string `json:"currentTitle"`
	YOE            string `json:"yoe"`
	StartAvail     string `json:"startAvailability"`
	DesiredComp    string `json:"desiredComp"`
	HowHeard       string `json:"howHeard"`
	SponsorExplain string `json:"sponsorshipExplain"`

	CurrentlyEmployed bool  `json:"currentlyEmployed"`
	WorkAuthorized    *bool `json:"workAuthorized"` // default true
	NeedsSponsorship  *bool `json:"needsSponsorship"`
	WillingToRelocate bool  `json:"willingToRelocate"`
	Over18            *bool `json:"over18"` // default true
	NoNoncompete      bool  `json:"noNoncompete"`
	CleanRecord       *bool `json:"cleanRecord"` // nil = skip for review
	IsStudent         bool  `json:"isStudent"`
}

func def(p *bool, d bool) bool {
	if p == nil {
		return d
	}
	return *p
}

// LoadProfile reads a profile JSON file.
func LoadProfile(path string) (Profile, error) {
	var p Profile
	b, err := os.ReadFile(path)
	if err != nil {
		return p, err
	}
	if err := json.Unmarshal(b, &p); err != nil {
		return p, fmt.Errorf("profile %s: %w", path, err)
	}
	return p, nil
}

var (
	demographicRE = regexp.MustCompile(`(?i)\bgender\b|gender identity|transgender|sexual orientation|\brace\b|racial|ethnic|hispanic|latino|\bveteran\b|military status|disabilit|disabled|age range|age group|(your|current) age\b|what is your age|\bdate of birth\b|religio|diversity|\beeo\b|equal employment|do you identify as`)
	pronounRE     = regexp.MustCompile(`(?i)(gender\s+)?pronouns?`)
	sourceRE      = regexp.MustCompile(`(?i)how did you hear|hear about (this|us|the)|referral source|source of application|where did you (hear|find)`)
	declineRE     = regexp.MustCompile(`(?i)decline|prefer not|not to (say|disclose|answer)|don'?t wish|do not (wish|want)|not listed`)
	consentRE     = regexp.MustCompile(`(?i)\bconsent\b|opt[- ]?in|\bsms\b|text message|marketing|newsletter|promotional|(receive|send me).*(emails?|updates|communications?|messages?|offers)|subscribe|keep (me|my).*(talent|pool|file)|future (opportunities|roles)`)
	salaryRE      = regexp.MustCompile(`(?i)\b(salary|compensation|gross|gehalt|annual pay|base pay|ote)\b|desired (compensation|salary|pay)|expected (salary|compensation|pay)`)
	yesNoStartRE  = regexp.MustCompile(`(?i)^\s*(are|do|does|did|have|has|will|would|can|could|is|were|was)\b`)
)

// SalaryRE exposes the anchored salary matcher for tests and callers.
func SalaryRE() *regexp.Regexp { return salaryRE }

// IsDemographic reports whether a label asks a demographic/EEO question.
func IsDemographic(label string) bool { return demographicRE.MatchString(label) }

// Evaluator evaluates labels against a profile.
type Evaluator struct {
	Profile Profile
	// Now supplies the clock for date answers; nil means time.Now.
	Now func() time.Time
}

// NewEvaluator returns an evaluator for p.
func NewEvaluator(p Profile) *Evaluator { return &Evaluator{Profile: p} }

func skip(rule, reason string) Decision {
	return Decision{Action: ActionSkip, Rule: rule, Reason: reason}
}

// Eval decides how to answer label. options is the list of choices the form
// offers (nil for free text).
func (e *Evaluator) Eval(label string, options []string) Decision {
	label = strings.TrimSpace(label)
	if label == "" {
		return skip("empty-label", "no label given")
	}
	opts := cleanOptions(options)

	// 1. Pronouns: declining is the only demographic-adjacent answer allowed.
	if pronounRE.MatchString(label) {
		if IsDemographic(pronounRE.ReplaceAllString(label, " ")) {
			return skip("demographic", "demographic question is never auto-answered")
		}
		if len(opts) == 0 {
			return Decision{Answer: "Prefer not to say", Action: ActionAnswer, Rule: "pronouns-decline", Reason: "declining to state pronouns"}
		}
		for _, o := range opts {
			if declineRE.MatchString(o) {
				return Decision{Answer: o, Action: ActionAnswer, Rule: "pronouns-decline", Reason: "declining to state pronouns"}
			}
		}
		return skip("pronouns-decline", "WARNING: no decline option offered for pronouns; left blank")
	}

	// 2. Demographic / EEO / diversity: never answered.
	if demographicRE.MatchString(label) {
		return skip("demographic", "demographic question is never auto-answered")
	}

	// 3. Consent and marketing opt-ins never default to Yes.
	if consentRE.MatchString(label) {
		return e.noOnly(label, opts)
	}

	// 4. Yes/No groups: plain Yes/No rules sit above every prose rule.
	if isYesNo(opts) || yesNoStartRE.MatchString(label) {
		want, rule, ok := e.YesNo(label)
		if ok {
			if len(opts) == 0 {
				return Decision{Answer: title(want), Action: ActionAnswer, Rule: rule, Reason: "yes/no rule"}
			}
			if o, found := matchOption(want, opts); found {
				return Decision{Answer: o, Action: ActionAnswer, Rule: rule, Reason: "yes/no rule"}
			}
			return skip(rule, fmt.Sprintf("WARNING: no option matches %q; left blank", want))
		}
		if isYesNo(opts) {
			return skip("yesno-unknown", "WARNING: no rule for this Yes/No question; left blank")
		}
	}

	// 5. Free-text rules.
	text, rule := e.text(label)
	if text == "" {
		return skip("no-rule", "WARNING: no rule matches this question; left blank")
	}
	act := ActionAnswer
	reason := "profile text rule"
	if rule == "salary-default" {
		act, reason = ActionWarn, "generic salary answer; review before submitting"
	}
	if len(opts) > 0 {
		if o, found := matchOption(text, opts); found {
			return Decision{Answer: o, Action: act, Rule: rule, Reason: reason}
		}
		return skip(rule, "WARNING: no option matches the intended answer; left blank")
	}
	return Decision{Answer: text, Action: act, Rule: rule, Reason: reason}
}

// noOnly answers a consent question with No/decline, or skips.
func (e *Evaluator) noOnly(label string, opts []string) Decision {
	if len(opts) == 0 {
		return Decision{Answer: "No", Action: ActionWarn, Rule: "consent-no", Reason: "consent and marketing opt-ins never default to Yes"}
	}
	if o, ok := matchOption("no", opts); ok {
		return Decision{Answer: o, Action: ActionWarn, Rule: "consent-no", Reason: "consent and marketing opt-ins never default to Yes"}
	}
	for _, o := range opts {
		if declineRE.MatchString(o) {
			return Decision{Answer: o, Action: ActionWarn, Rule: "consent-no", Reason: "consent and marketing opt-ins never default to Yes"}
		}
	}
	return skip("consent-no", "WARNING: consent question has no No/decline option; left blank")
}

var (
	reCurrentlyEmployed = regexp.MustCompile(`currently employed|currently working\b`)
	reFormerEmployee    = regexp.MustCompile(`previously been employed|former employee|previous employee|ever (worked|been employed)`)
	reInterviewed       = regexp.MustCompile(`interviewed (with|at|for|here)|previously interviewed|ever interviewed|interview(ed)? .*before`)
	reReferred          = regexp.MustCompile(`referred (by|from)|were you referred|referral`)
	reKnowAnyone        = regexp.MustCompile(`do you know (anyone|someone|any ?one)|know anyone (who works|at|currently)|any (friends|contacts|connections) (who work|at)`)
	reSanctioned        = regexp.MustCompile(`\b(sanctioned|cuba|iran|north korea|syria|russia|belarus|crimea)\b`)
	reAuthorized        = regexp.MustCompile(`authorized to work|legally authorized|eligible to work|authori[sz]ation to work|right to work`)
	reAuthInverted      = regexp.MustCompile(`unrestricted work authori[sz]ation|without (visa |any )?sponsorship|not require sponsorship|do not require sponsorship|work.*without.*sponsorship`)
	reSponsor           = regexp.MustCompile(`require.*sponsorship|need.*sponsorship|require.*visa|need.*visa|now or in the future.*sponsor|sponsorship (now or in the future|to work|in the future)|visa sponsorship`)
	reRelocate          = regexp.MustCompile(`willing to (commute|relocate)|relocate to|live near|bay area|based in|hybrid|in-?office|on-?site|come (in|into) (the )?office|days (a|per) week|comfortable working`)
	reOver18            = regexp.MustCompile(`are you (over )?18|over the age|18 years|age of majority`)
	reNoncompete        = regexp.MustCompile(`conflict of interest|non[- ]?compete|nda preventing`)
	reCriminal          = regexp.MustCompile(`prior conviction|felony|criminal`)
	reProductUser       = regexp.MustCompile(`are you (a|an) [\w .'’-]*\b(user|customer)\b|are you a (user|customer) of|do you (currently )?use (our|the) (product|app|tool|service)|have you (ever )?used (our|the|this) (product|app|tool|service)`)
	reStudent           = regexp.MustCompile(`currently enrolled|are you (currently )?a (full[- ]?time )?student|student or new grad|\bnew grad(uate)?\b|enrolled in (a )?(full[- ]?time )?(education|school|university|degree|classes|program)`)
)

// YesNo applies the plain Yes/No rules. ok is false when no rule applies (the
// caller must skip, never guess). Later rules override earlier ones, as in the
// original policy, except that sponsorship phrasings are handled exclusively.
func (e *Evaluator) YesNo(label string) (want, rule string, ok bool) {
	q := strings.ToLower(label)
	p := e.Profile
	set := func(w, r string) { want, rule, ok = w, r, true }
	b := func(v bool) string {
		if v {
			return "yes"
		}
		return "no"
	}

	if reCurrentlyEmployed.MatchString(q) {
		set(b(p.CurrentlyEmployed), "employment-status")
	}
	if reFormerEmployee.MatchString(q) {
		set("no", "former-employee")
	}
	if reInterviewed.MatchString(q) {
		set("no", "prior-interview")
	}
	if reReferred.MatchString(q) {
		set("no", "referral")
	}
	if reKnowAnyone.MatchString(q) {
		set("no", "know-anyone")
	}
	if reSanctioned.MatchString(q) {
		set("no", "sanctioned")
	}

	auth := reAuthorized.MatchString(q)
	inv := reAuthInverted.MatchString(q)
	spon := reSponsor.MatchString(q)
	needs := def(p.NeedsSponsorship, false)
	switch {
	case (auth && (spon || inv)) || (auth && inv):
		// Compound questions mix two answers; never guess.
		return "", "work-auth-compound", false
	case inv:
		set(b(!needs), "sponsorship-inverted")
	case spon:
		set(b(needs), "sponsorship")
	case auth:
		set(b(def(p.WorkAuthorized, true)), "work-authorization")
	}

	if reRelocate.MatchString(q) {
		set(b(p.WillingToRelocate), "relocation")
	}
	if reOver18.MatchString(q) {
		set(b(def(p.Over18, true)), "over-18")
	}
	if reNoncompete.MatchString(q) {
		set(b(!p.NoNoncompete), "noncompete")
	}
	if reCriminal.MatchString(q) {
		if p.CleanRecord != nil && *p.CleanRecord {
			set("no", "criminal-record")
		} else {
			return "", "criminal-record", false
		}
	}
	if reProductUser.MatchString(q) {
		set("no", "product-user")
	}
	if reStudent.MatchString(q) {
		set(b(p.IsStudent), "student")
	}
	return want, rule, ok
}

var (
	reLinkedIn = regexp.MustCompile(`linkedin`)
	reGitHub   = regexp.MustCompile(`github`)
	reWebsite  = regexp.MustCompile(`website|portfolio|personal site`)
	reFull     = regexp.MustCompile(`full name`)
	reFirst    = regexp.MustCompile(`first name`)
	reLast     = regexp.MustCompile(`last name|surname|family name`)
	rePref     = regexp.MustCompile(`preferred\s+(first\s+)?name`)
	reLoc      = regexp.MustCompile(`current location|place of residence|where.*located|city.*(state|located)|where (are you|do you (live|reside))|location`)
	reCity     = regexp.MustCompile(`^city\b|^town\b|town/city`)
	reState    = regexp.MustCompile(`^state\b|state/province|province`)
	reZip      = regexp.MustCompile(`zip|postal`)
	reAddr     = regexp.MustCompile(`address line 1|street address|^address\b`)
	reCompany  = regexp.MustCompile(`current company|company name|employer|most recent company`)
	reTitle    = regexp.MustCompile(`job title|recent job title|current title|role title|current role\b`)
	rePhone    = regexp.MustCompile(`phone`)
	reEmail    = regexp.MustCompile(`e-?mail`)
	reYOE      = regexp.MustCompile(`years of (relevant )?(software|engineering|professional) experience|years of experience|yoe|how many years`)
	reStart    = regexp.MustCompile(`start date|available start|when can you start|when (could|can) you (start|join)|available to (start|join)|earliest (month|date|time)|notice period`)
	reSponsorX = regexp.MustCompile(`sponsorship.*explain|if yes.*explain|explain.*sponsorship|visa status|current visa`)
	reTimeline = regexp.MustCompile(`accelerated timeline|competing offer|decision by|timeline for making|deadline for|need a decision`)
)

// text answers free-text labels from the profile. It returns "" when the
// profile has no value, never a placeholder guess.
func (e *Evaluator) text(label string) (string, string) {
	p := e.Profile
	lab := strings.ToLower(label)
	pick := func(v, rule string) (string, string) { return strings.TrimSpace(v), rule }
	switch {
	case sourceRE.MatchString(label):
		return pick(p.HowHeard, "source-question")
	case reLinkedIn.MatchString(lab):
		return pick(p.LinkedIn, "linkedin")
	case reGitHub.MatchString(lab):
		return pick(p.GitHub, "github")
	case reWebsite.MatchString(lab):
		return pick(p.Website, "website")
	case reFull.MatchString(lab):
		return pick(p.Name, "full-name")
	case reFirst.MatchString(lab) && !rePref.MatchString(lab):
		return pick(p.FirstName, "first-name")
	case reLast.MatchString(lab):
		return pick(p.LastName, "last-name")
	case rePref.MatchString(lab):
		return pick(p.PreferredName, "preferred-name")
	case reEmail.MatchString(lab):
		return pick(p.Email, "email")
	case reCity.MatchString(lab):
		return pick(p.City, "city")
	case reState.MatchString(lab):
		return pick(p.State, "state")
	case reLoc.MatchString(lab):
		return pick(p.LocationFull, "location")
	case reZip.MatchString(lab):
		return pick(p.Zip, "zip")
	case reAddr.MatchString(lab):
		return pick(p.AddressLine1, "address")
	case reCompany.MatchString(lab):
		return pick(p.CurrentEmpl, "current-company")
	case reTitle.MatchString(lab):
		return pick(p.CurrentTitle, "current-title")
	case rePhone.MatchString(lab):
		return pick(p.Phone, "phone")
	case reYOE.MatchString(lab):
		return pick(p.YOE, "years-experience")
	case reStart.MatchString(lab):
		if strings.Contains(lab, "date") && strings.Contains(lab, "mm/dd") {
			return e.startDate(), "start-date"
		}
		return pick(p.StartAvail, "start-availability")
	case salaryRE.MatchString(lab):
		if s := strings.TrimSpace(p.DesiredComp); s != "" {
			return s, "salary"
		}
		return "Open to discussion based on the full role and total compensation.", "salary-default"
	case reSponsorX.MatchString(lab):
		return pick(p.SponsorExplain, "sponsorship-explain")
	case reTimeline.MatchString(lab):
		return "No, I am on a standard timeline.", "timeline"
	}
	return "", ""
}

func (e *Evaluator) startDate() string {
	now := time.Now
	if e.Now != nil {
		now = e.Now
	}
	return now().Add(28 * 24 * time.Hour).Format("01/02/2006")
}

func cleanOptions(in []string) []string {
	var out []string
	for _, o := range in {
		if o = strings.TrimSpace(o); o != "" {
			out = append(out, o)
		}
	}
	return out
}

func isYesNo(opts []string) bool {
	if len(opts) < 2 || len(opts) > 3 {
		return false
	}
	var y, n bool
	for _, o := range opts {
		switch strings.ToLower(o) {
		case "yes":
			y = true
		case "no":
			n = true
		}
	}
	return y && n
}

func title(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// matchOption finds the option that expresses want. Short answers (yes/no)
// match an option equal to them or starting with them as a word ("Yes, I am").
// Longer answers also match by containment. It never falls back to a position.
func matchOption(want string, opts []string) (string, bool) {
	w := strings.ToLower(strings.TrimSpace(want))
	if w == "" {
		return "", false
	}
	for _, o := range opts {
		if strings.ToLower(o) == w {
			return o, true
		}
	}
	for _, o := range opts {
		lo := strings.ToLower(o)
		if strings.HasPrefix(lo, w) && (len(lo) == len(w) || !isLetter(lo[len(w)])) {
			return o, true
		}
	}
	if len(w) > 3 {
		for _, o := range opts {
			lo := strings.ToLower(o)
			if len(lo) >= 3 && (strings.Contains(lo, w) || strings.Contains(w, lo)) {
				return o, true
			}
		}
	}
	return "", false
}

func isLetter(c byte) bool { return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c >= 0x80 }
