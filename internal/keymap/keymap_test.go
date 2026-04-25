package keymap

import "testing"

func TestFlatTranslator(t *testing.T) {
	tr := &FlatTranslator{Namespace: "reddlx", Set: "kv"}

	cases := []struct {
		in   string
		want [3]string // ns, set, key
	}{
		{"post:12345", [3]string{"reddlx", "kv", "post:12345"}},
		{"sanskey", [3]string{"reddlx", "kv", "sanskey"}},
		{"", [3]string{"reddlx", "kv", ""}},
		{":foo", [3]string{"reddlx", "kv", ":foo"}},
	}

	for _, tc := range cases {
		t.Run(tc.in, func(t *testing.T) {
			ns, set, key := tr.Translate(tc.in)
			got := [3]string{ns, set, key}
			if got != tc.want {
				t.Errorf("Translate(%q) = %v, want %v", tc.in, got, tc.want)
			}
		})
	}
}

func TestPrefixSplitTranslator(t *testing.T) {
	tr := &PrefixSplitTranslator{
		Namespace:   "reddlx",
		Separator:   ":",
		FallbackSet: "kv",
		AllowedSets: map[string]bool{"post": true, "user": true},
	}

	cases := []struct {
		name                     string
		input                    string
		wantNs, wantSet, wantKey string
	}{
		{"post avec id", "post:12345", "reddlx", "post", "12345"},
		{"post avec sous-préfixe", "post:meta:12345", "reddlx", "post", "meta:12345"},
		{"user isolé", "user:42", "reddlx", "user", "42"},
		{"pas de préfixe", "sanskey", "reddlx", "kv", "sanskey"},
		{"préfixe interdit", "random:xxx", "reddlx", "kv", "random:xxx"},
		{"vide", "", "reddlx", "kv", ""},
		{"commence par séparateur", ":foo", "reddlx", "kv", ":foo"},
		{"séparateur seul", ":", "reddlx", "kv", ":"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ns, set, key := tr.Translate(tc.input)
			if ns != tc.wantNs || set != tc.wantSet || key != tc.wantKey {
				t.Errorf("Translate(%q) = (%q,%q,%q), want (%q,%q,%q)",
					tc.input, ns, set, key, tc.wantNs, tc.wantSet, tc.wantKey)
			}
		})
	}
}

func TestPrefixSplitTranslator_NoAllowlist(t *testing.T) {
	// Sans allowlist, tous les préfixes sont promus.
	tr := &PrefixSplitTranslator{
		Namespace:   "reddlx",
		Separator:   ":",
		FallbackSet: "kv",
	}

	ns, set, key := tr.Translate("nimporte:quoi")
	if ns != "reddlx" || set != "nimporte" || key != "quoi" {
		t.Errorf("sans allowlist: (%q,%q,%q)", ns, set, key)
	}
}

func TestNew(t *testing.T) {
	cases := []struct {
		name     string
		strategy string
		wantErr  bool
		wantType string
	}{
		{"défaut (vide) → flat", "", false, "*keymap.FlatTranslator"},
		{"flat explicite", "flat", false, "*keymap.FlatTranslator"},
		{"prefix_split", "prefix_split", false, "*keymap.PrefixSplitTranslator"},
		{"inconnu", "bogus", true, ""},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tr, err := New(tc.strategy, "ns", "kv", ":", []string{"post"})
			if tc.wantErr {
				if err == nil {
					t.Fatal("attendu erreur")
				}
				return
			}
			if err != nil {
				t.Fatalf("erreur inattendue: %v", err)
			}
			if tr == nil {
				t.Fatal("translator nil")
			}
		})
	}
}

func TestNew_PrefixSplit_DefaultSeparator(t *testing.T) {
	tr, err := New("prefix_split", "ns", "kv", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	ns, set, key := tr.Translate("a:b")
	if ns != "ns" || set != "a" || key != "b" {
		t.Errorf("séparateur par défaut devrait être ':', got (%q,%q,%q)", ns, set, key)
	}
}
