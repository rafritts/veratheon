package answer

import "testing"

func TestCustodian(t *testing.T) {
	cases := []struct{ named, caller, lib, chief, want string }{
		{"finance-bot", "seller", "keeper", "helper", "finance-bot"},
		{"seller", "seller", "keeper", "helper", "you"},
		{"", "seller", "keeper", "helper", "keeper (the librarian)"},
		{"", "keeper", "keeper", "helper", "you (the librarian)"},
		{"", "seller", "librarian", "helper", "the librarian"},
		{"", "seller", "", "helper", "helper (the Chief of Staff, as there is no librarian)"},
		{"", "helper", "", "helper", "you (the Chief of Staff, as there is no librarian)"},
		{"", "seller", "", "chief-of-staff", "the Chief of Staff (as there is no librarian)"},
		{"", "seller", "", "", "the human (there is no librarian or Chief of Staff)"},
	}
	for _, c := range cases {
		if got := Custodian(c.named, c.caller, c.lib, c.chief); got != c.want {
			t.Errorf("Custodian(%q, %q, %q, %q) = %q, want %q", c.named, c.caller, c.lib, c.chief, got, c.want)
		}
	}
}
