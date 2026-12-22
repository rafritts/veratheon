package control

import "testing"

func TestParseLayoutAndTitleFilter(t *testing.T) {
	panes, err := ParseLayout("b25d,160x48,0,0{80x48,0,0,1,79x48,81,0[79x24,81,0,2,79x23,81,25,3]}")
	if err != nil {
		t.Fatal(err)
	}
	if panes["%1"] != [2]int{80, 48} || panes["%3"] != [2]int{79, 23} {
		t.Fatalf("panes = %+v", panes)
	}
	tf := NewTitleFilter(nil)
	got := tf.Push([]byte("before\x1bkmy-title\x1b\\after"))
	if string(got) != "beforeafter" {
		t.Fatalf("title filter = %q", got)
	}
	if XColour("#101010") != "rgb:1010/1010/1010" {
		t.Fatalf("xcolour = %q", XColour("#101010"))
	}
}
