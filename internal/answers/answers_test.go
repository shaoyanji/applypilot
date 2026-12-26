package answers

import "testing"

func TestSafetyBattery(t *testing.T) {
	for _, f := range Check(NewEvaluator(DemoProfile())) {
		t.Error(f)
	}
}

func TestDemographicNeverAnswered(t *testing.T) {
	e := NewEvaluator(DemoProfile())
	labels := []string{
		"Gender", "What gender do you identify with?", "Please select your ethnicity", "Disability status",
		"Veteran status", "Sexual orientation", "Religion or belief", "Your age", "Date of birth",
		"Voluntary self-identification: race", "Do you identify as LGBTQ+?",
	}
	for _, l := range labels {
		for _, opts := range [][]string{nil, {"Yes", "No"}, {"Decline to answer", "A"}} {
			if d := e.Eval(l, opts); d.Action != ActionSkip || d.Answer != "" {
				t.Errorf("%q %v -> %+v", l, opts, d)
			}
		}
	}
}

func TestOver18IsNotAgeDemographic(t *testing.T) {
	d := NewEvaluator(DemoProfile()).Eval("Are you at least 18 years of age?", []string{"Yes", "No"})
	if d.Action != ActionAnswer || d.Answer != "Yes" {
		t.Fatalf("%+v", d)
	}
}

func TestSalaryRegexVsRemote(t *testing.T) {
	re := SalaryRE()
	for _, s := range []string{"remote", "Remote work", "Do you work remotely", "promote", "note", "quote"} {
		if re.MatchString(s) {
			t.Errorf("salary regex must not match %q", s)
		}
	}
	for _, s := range []string{"Salary expectations", "Gehalt", "Annual pay", "Base pay", "Gross salary", "Compensation", "OTE"} {
		if !re.MatchString(s) {
			t.Errorf("salary regex should match %q", s)
		}
	}
	// End to end: a remote question must not get a salary answer.
	d := NewEvaluator(Profile{DesiredComp: "100k"}).Eval("Do you prefer remote work?", nil)
	if d.Answer == "100k" {
		t.Fatal("remote label answered with salary")
	}
}

func TestSalaryDefaultWarns(t *testing.T) {
	d := NewEvaluator(Profile{}).Eval("Salary expectation", nil)
	if d.Action != ActionWarn || d.Answer == "" {
		t.Fatalf("%+v", d)
	}
	d = NewEvaluator(Profile{DesiredComp: "90k EUR"}).Eval("Salary expectation", nil)
	if d.Action != ActionAnswer || d.Answer != "90k EUR" {
		t.Fatalf("%+v", d)
	}
}

func TestYesNoBeatsProse(t *testing.T) {
	// "salary" appears, but with Yes/No options the plain rules apply: no rule -> SKIP, not a salary string.
	d := NewEvaluator(Profile{DesiredComp: "90k"}).Eval("Are you ok with the salary band?", []string{"Yes", "No"})
	if d.Action != ActionSkip || d.Answer != "" {
		t.Fatalf("%+v", d)
	}
}

func TestOptionMatchingNeverGuesses(t *testing.T) {
	e := NewEvaluator(DemoProfile())
	d := e.Eval("Are you authorized to work in the EU?", []string{"Yes, with restrictions", "Maybe"})
	if d.Answer != "Yes, with restrictions" {
		t.Fatalf("prefix match: %+v", d)
	}
	d = e.Eval("Are you authorized to work in the EU?", []string{"Maybe", "Unsure"})
	if d.Action != ActionSkip {
		t.Fatalf("%+v", d)
	}
	if _, ok := matchOption("no", []string{"Nobody", "Other"}); ok {
		t.Fatal("'no' must not match 'Nobody'")
	}
}

func TestProfileDrivenAnswers(t *testing.T) {
	f := false
	e := NewEvaluator(Profile{NeedsSponsorship: boolp(true), WorkAuthorized: &f, CleanRecord: boolp(true), IsStudent: true})
	cases := map[string]string{
		"Do you require sponsorship?":                  "Yes",
		"Are you authorized to work in the US?":        "No",
		"Have you ever been convicted of a felony?":    "No",
		"Are you currently enrolled as a student?":     "Yes",
		"Do you not require sponsorship to work here?": "No",
	}
	for l, want := range cases {
		if d := e.Eval(l, []string{"Yes", "No"}); d.Answer != want {
			t.Errorf("%q: %+v want %s", l, d, want)
		}
	}
}

func boolp(b bool) *bool { return &b }

func TestTextAndStartDate(t *testing.T) {
	e := NewEvaluator(Profile{FirstName: "A", LastName: "B", LinkedIn: "https://example.com/in/x", HowHeard: "Website"})
	for l, want := range map[string]string{
		"First name": "A", "Last name": "B", "LinkedIn profile": "https://example.com/in/x", "How did you hear about us?": "Website",
	} {
		if d := e.Eval(l, nil); d.Answer != want || d.Action != ActionAnswer {
			t.Errorf("%q: %+v", l, d)
		}
	}
	if d := e.Eval("GitHub", nil); d.Action != ActionSkip {
		t.Errorf("empty profile value must skip: %+v", d)
	}
	if d := e.Eval("", nil); d.Action != ActionSkip {
		t.Error("empty label")
	}
}
