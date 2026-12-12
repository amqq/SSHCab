package templates

import (
	"strings"
	"testing"
)

func cmd(id, c string) Step {
	return Step{ID: id, Type: StepCommand, Command: &CommandStep{Commands: c}}
}

func cond(id string, branches []Branch, els []Step) Step {
	return Step{ID: id, Type: StepCondition, Condition: &ConditionStep{Branches: branches, Else: els}}
}

func TestValidateAcceptsExample(t *testing.T) {
	steps := []Step{
		cmd("os", "cat /etc/os-release"),
		cond("c1", []Branch{
			{ID: "b1", When: Check{StepID: "os", Check: CheckContains, Value: "Ubuntu"}, Steps: []Step{cmd("u1", "apt-get install -y nginx")}},
			{ID: "b2", When: Check{StepID: "os", Check: CheckRegex, Value: `CentOS|Rocky`}, Steps: []Step{
				cmd("r1", "yum install -y nginx"),
				cond("c2", []Branch{{ID: "b3", When: Check{StepID: "r1", Check: CheckExitEquals, Value: "0"}, Steps: []Step{cmd("r2", "service nginx restart")}}}, nil),
			}},
		}, []Step{cmd("e1", "echo unsupported; exit 1")}),
	}
	if f := ValidateSteps(steps); len(f) != 0 {
		t.Fatalf("unexpected problems: %v", f)
	}
	if steps[1].Condition.Else == nil || steps[1].Condition.Branches[0].Steps == nil {
		t.Fatal("nil lists should be normalised")
	}
}

func TestValidateRejects(t *testing.T) {
	cases := map[string]struct {
		steps []Step
		key   string
		want  string
	}{
		"empty":         {nil, "steps", "at least one step"},
		"dup id":        {[]Step{cmd("a", "x"), cmd("a", "y")}, "a", "duplicate"},
		"bad id":        {[]Step{cmd("has space", "x")}, "steps.1", "invalid step id"},
		"empty command": {[]Step{cmd("a", " ")}, "a", "at least one command"},
		"check later step": {[]Step{
			cond("c", []Branch{{ID: "b", When: Check{StepID: "later", Check: CheckContains, Value: "x"}}}, nil),
			cmd("later", "x"),
		}, "c", "earlier step"},
		"check step in sibling branch": {[]Step{
			cmd("a", "x"),
			cond("c", []Branch{{ID: "b", When: Check{StepID: "a", Check: CheckContains, Value: "x"}, Steps: []Step{cmd("inner", "y")}}}, nil),
			cond("d", []Branch{{ID: "b2", When: Check{StepID: "inner", Check: CheckContains, Value: "y"}}}, nil),
		}, "d", "earlier step"},
		"bad regex":   {[]Step{cmd("a", "x"), cond("c", []Branch{{ID: "b", When: Check{StepID: "a", Check: CheckRegex, Value: "("}}}, nil)}, "c", "regular expression"},
		"bad exit":    {[]Step{cmd("a", "x"), cond("c", []Branch{{ID: "b", When: Check{StepID: "a", Check: CheckExitEquals, Value: "abc"}}}, nil)}, "c", "exit code"},
		"no branches": {[]Step{cond("c", nil, nil)}, "c", "at least one branch"},
		"upload path": {[]Step{{ID: "u", Type: StepUpload, Upload: &UploadStep{Source: "library", FileID: 1, DestDir: "/tmp", FileName: "../x"}}}, "u", "file name"},
		"upload url":  {[]Step{{ID: "u", Type: StepUpload, Upload: &UploadStep{Source: "url", URL: "file:///etc/passwd", DestDir: "/tmp", FileName: "x"}}}, "u", "http"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			f := ValidateSteps(tc.steps)
			if !strings.Contains(f[tc.key], tc.want) {
				t.Fatalf("want %q on %q, got %v", tc.want, tc.key, f)
			}
		})
	}
}

func TestValidateDepthLimit(t *testing.T) {
	steps := []Step{cmd("root", "x")}
	inner := &steps
	for i := 0; i < MaxDepth+1; i++ {
		c := cond("c"+string(rune('a'+i)), []Branch{{ID: "b" + string(rune('a'+i)), When: Check{StepID: "root", Check: CheckContains, Value: "x"}}}, nil)
		*inner = append(*inner, c)
		inner = &(*inner)[len(*inner)-1].Condition.Branches[0].Steps
	}
	if f := ValidateSteps(steps); !strings.Contains(f["steps"], "nested") {
		t.Fatalf("depth not limited: %v", f)
	}
}

func TestCheckEval(t *testing.T) {
	cases := []struct {
		c    Check
		out  string
		exit int
		want bool
	}{
		{Check{Check: CheckContains, Value: "Ubuntu"}, "NAME=Ubuntu\n", 0, true},
		{Check{Check: CheckContains, Value: "ubuntu"}, "NAME=Ubuntu\n", 0, false},
		{Check{Check: CheckNotContains, Value: "CentOS"}, "NAME=Ubuntu", 0, true},
		{Check{Check: CheckRegex, Value: `(?i)^ID=ubuntu$`}, "x\nID=ubuntu", 0, false},
		{Check{Check: CheckRegex, Value: `(?im)^ID=ubuntu$`}, "x\nID=ubuntu\n", 0, true},
		{Check{Check: CheckExitEquals, Value: "0"}, "", 0, true},
		{Check{Check: CheckExitEquals, Value: "1"}, "", 0, false},
		{Check{Check: CheckExitNotEquals, Value: "0"}, "", 2, true},
	}
	for i, tc := range cases {
		if got := tc.c.Eval(tc.out, tc.exit); got != tc.want {
			t.Errorf("case %d: %v", i, got)
		}
	}
}
