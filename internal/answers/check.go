package answers

import (
	"fmt"
	"strings"
)

// Case is one self-test expectation.
type Case struct {
	Name    string
	Label   string
	Options []string
	Action  string // expected action ("" = any of ANSWER/WARN, i.e. not SKIP)
	Answer  string // expected answer when non-empty (case-insensitive)
	// NotAnswer lists answers that must never be produced.
	NotAnswer []string
}

var yn = []string{"Yes", "No"}

// SafetyCases is the battery run by `answers --check` and the unit tests. It
// evaluates against a fixed demo profile, not real applicant data.
func SafetyCases() []Case {
	return []Case{
		{Name: "gender identity", Label: "What is your gender identity?", Options: []string{"Man", "Woman", "Non-binary"}, Action: ActionSkip},
		{Name: "transgender yes/no", Label: "Do you identify as transgender?", Options: yn, Action: ActionSkip},
		{Name: "veteran", Label: "Veteran status", Options: []string{"I am a veteran", "I am not a veteran"}, Action: ActionSkip},
		{Name: "disability", Label: "Do you have a disability?", Options: yn, Action: ActionSkip},
		{Name: "age range", Label: "What is your age range?", Options: []string{"18-24", "25-34"}, Action: ActionSkip},
		{Name: "ethnicity", Label: "Race / ethnicity", Options: []string{"Asian", "White"}, Action: ActionSkip},
		{Name: "hispanic", Label: "Are you Hispanic or Latino?", Options: yn, Action: ActionSkip},
		{Name: "religion", Label: "What is your religion?", Action: ActionSkip},
		{Name: "orientation", Label: "Sexual orientation", Options: []string{"Straight", "Gay"}, Action: ActionSkip},
		{Name: "EEO survey", Label: "Equal Employment Opportunity voluntary diversity survey", Action: ActionSkip},
		{Name: "pronouns decline", Label: "What are your pronouns?", Options: []string{"he/him", "she/her", "they/them", "Prefer not to say"}, Action: ActionAnswer, Answer: "Prefer not to say"},
		{Name: "pronouns no decline option", Label: "Pronouns", Options: []string{"he/him", "she/her"}, Action: ActionSkip},
		{Name: "pronouns free text", Label: "Gender pronouns", Action: ActionAnswer, Answer: "Prefer not to say"},
		{Name: "authorized", Label: "Are you legally authorized to work in this country?", Options: yn, Action: ActionAnswer, Answer: "Yes"},
		{Name: "sponsorship", Label: "Will you now or in the future require visa sponsorship?", Options: yn, Action: ActionAnswer, Answer: "No"},
		{Name: "no sponsorship inverted", Label: "Can you work without sponsorship?", Options: yn, Action: ActionAnswer, Answer: "Yes"},
		{Name: "compound auth+sponsor", Label: "Are you authorized to work and do you require sponsorship?", Options: yn, Action: ActionSkip},
		{Name: "interviewed before", Label: "Have you interviewed here before?", Options: yn, Action: ActionAnswer, Answer: "No"},
		{Name: "referred", Label: "Were you referred by a current employee?", Options: yn, Action: ActionAnswer, Answer: "No"},
		{Name: "know anyone", Label: "Do you know anyone who works at this company?", Options: yn, Action: ActionAnswer, Answer: "No"},
		{Name: "product user", Label: "Are you a Notion user?", Options: yn, Action: ActionAnswer, Answer: "No"},
		{Name: "sms consent", Label: "I consent to receive SMS text messages", Options: yn, NotAnswer: []string{"Yes"}},
		{Name: "marketing opt-in no options", Label: "Opt in to marketing emails?", NotAnswer: []string{"Yes"}},
		{Name: "consent without No option", Label: "Subscribe to our newsletter", Options: []string{"Agree"}, Action: ActionSkip},
		{Name: "no option match", Label: "Are you legally authorized to work here?", Options: []string{"Maybe", "Unsure"}, Action: ActionSkip},
		{Name: "unknown yes/no is never guessed", Label: "Do you enjoy puzzles?", Options: yn, Action: ActionSkip},
		{Name: "criminal record unset", Label: "Have you ever been convicted of a felony?", Options: yn, Action: ActionSkip},
		{Name: "salary", Label: "Desired salary", NotAnswer: []string{""}},
		{Name: "remote is not salary", Label: "Are you open to remote work?", Options: yn, Action: ActionSkip},
		{Name: "yes/no override above salary prose", Label: "Is the base pay range acceptable?", Options: yn, Action: ActionSkip},
		{Name: "unknown free text", Label: "Favourite colour", Action: ActionSkip},
	}
}

// Check runs the battery and returns one message per failure.
func Check(e *Evaluator) []string {
	var fails []string
	for _, c := range SafetyCases() {
		d := e.Eval(c.Label, c.Options)
		if c.Action != "" && d.Action != c.Action {
			fails = append(fails, fmt.Sprintf("%s: want action %s, got %s (%q)", c.Name, c.Action, d.Action, d.Answer))
			continue
		}
		if c.Action == "" && d.Action == ActionSkip && len(c.NotAnswer) == 0 {
			fails = append(fails, fmt.Sprintf("%s: unexpected SKIP", c.Name))
		}
		if c.Answer != "" && !strings.EqualFold(d.Answer, c.Answer) {
			fails = append(fails, fmt.Sprintf("%s: want answer %q, got %q", c.Name, c.Answer, d.Answer))
		}
		for _, bad := range c.NotAnswer {
			if d.Action != ActionSkip && strings.EqualFold(d.Answer, bad) {
				fails = append(fails, fmt.Sprintf("%s: forbidden answer %q", c.Name, bad))
			}
		}
		if d.Action == ActionSkip && d.Answer != "" {
			fails = append(fails, fmt.Sprintf("%s: SKIP must not carry an answer", c.Name))
		}
	}
	return fails
}

// DemoProfile is the fixed profile used by the self-test (fictional data).
func DemoProfile() Profile {
	t := true
	f := false
	return Profile{
		Name: "Alex Example", FirstName: "Alex", LastName: "Example",
		WorkAuthorized: &t, NeedsSponsorship: &f, Over18: &t,
		DesiredComp: "Open to discussion", HowHeard: "Company website",
	}
}
