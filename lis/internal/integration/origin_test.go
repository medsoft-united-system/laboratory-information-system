package integration

import "testing"

func TestParseOrigin(t *testing.T) {
	for _, tc := range []struct{ input, want string }{
		{"https://his.example", "https://his.example"},
		{"https://HIS.example:5201/fhir/", "https://his.example:5201"},
		{"http://his.example", ""}, {"https://user:pass@his.example", ""},
		{"https://his.example/fhir?token=x", ""}, {"https://his.example/#x", ""},
		{"https://his.example/other", ""}, {"https://his.example/%66hir", ""},
		{"https://his.example:bad", ""}, {"https://his.example:0", ""},
	} {
		t.Run(tc.input, func(t *testing.T) {
			got, err := ParseOrigin(tc.input)
			if tc.want == "" {
				if err == nil {
					t.Fatal("unsafe URL accepted")
				}
				return
			}
			if err != nil || got.String() != tc.want || got.FHIR() != tc.want+"/fhir" {
				t.Fatalf("got %v, %v", got, err)
			}
		})
	}
}
