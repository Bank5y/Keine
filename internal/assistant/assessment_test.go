package assistant

import "testing"

func TestReadScoresTakesTheScoresOutOfAReply(t *testing.T) {
	reply := "```json\n" + `{"overall": {"score": 4, "reason": " 证明多 "}, "math": {"score": 5, "reason": "测度论"}, "prerequisites": {"score": 3, "reason": "要懂前作"},
		"abstraction": {"score": 4, "reason": "新概念多"}, "experiments": {"score": 1, "reason": "纯理论，没有实验"}, "length": {"score": 2, "reason": "八页"}}` + "\n```"
	s, err := ReadScores(reply)
	if err != nil {
		t.Fatal(err)
	}
	if s["overall"] != (Score{4, "证明多"}) || s["math"].Score != 5 || s["experiments"].Score != 1 || len(s) != 6 {
		t.Errorf("scores: %v", s)
	}
}

func TestReadScoresRefusesWhatIsNotAScore(t *testing.T) {
	for name, reply := range map[string]string{
		"no object":           "很难。",
		"out of range":        `{"overall": {"score": 6, "reason": "x"}}`,
		"a fraction":          `{"overall": {"score": 3.5, "reason": "x"}, "math": {"score": 3, "reason": "x"}, "prerequisites": {"score": 3, "reason": "x"}, "abstraction": {"score": 3, "reason": "x"}, "experiments": {"score": 3, "reason": "x"}, "length": {"score": 3, "reason": "x"}}`,
		"no reason":           `{"overall": {"score": 3, "reason": ""}, "math": {"score": 3, "reason": "x"}, "prerequisites": {"score": 3, "reason": "x"}, "abstraction": {"score": 3, "reason": "x"}, "experiments": {"score": 3, "reason": "x"}, "length": {"score": 3, "reason": "x"}}`,
		"a dimension missing": `{"overall": {"score": 3, "reason": "x"}, "math": {"score": 3, "reason": "x"}}`,
	} {
		if _, err := ReadScores(reply); err == nil {
			t.Errorf("%s: read", name)
		}
	}
}
