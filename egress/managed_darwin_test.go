package egress

import (
	"errors"
	"testing"
)

// Only a clear no lets the option pass. A yes is told from an answer that is cut short
// or in another form: the owner reads which of the two it is.
func TestEnrollment(t *testing.T) {
	for out, want := range map[string]error{
		"Enrolled via DEP: No\nMDM enrollment: No\n":                                         nil,
		"Enrolled via DEP: No\nMDM enrollment: Yes\nMDM server: https://mdm.example.com/x\n": ErrManaged,
		"Enrolled via DEP: No\nMDM enrollment: Yes (User Approved)\n":                        ErrManaged,
		"Enrolled via DEP: Yes\nMDM enrollment: No\n":                                        ErrManaged,
		"MDM enrollment: Yes\n":                                                              ErrManaged,
		"Enrolled via DEP: No\n":                                                             ErrUnchecked, "MDM enrollment: No\n": ErrUnchecked, "": ErrUnchecked, "No\nNo\n": ErrUnchecked,
		"Error: something\nMDM enrollment: No\n": ErrUnchecked, "Enrolled via DEP: Unknown\nMDM enrollment: No\n": ErrUnchecked,
	} {
		if got := enrollment(out); got != want {
			t.Errorf("%q: %v, want %v", out, got, want)
		}
	}
}

// The system's program is there and its answer is one of the two, on this Mac.
func TestManagedAnswers(t *testing.T) {
	if err := managed(); err != nil && !errors.Is(err, ErrManaged) && !errors.Is(err, ErrUnchecked) {
		t.Error(err)
	} else {
		t.Logf("this Mac: %v", err)
	}
}
