package main

import (
	"fmt"
	"strings"
	"testing"
)

// The rule tests in game_test.go place players at exact maze coordinates, so they only mean
// something if the tests run on mazeMap. This fails loudly if the default ever changes.
func TestRuleTestsRunOnTheMaze(t *testing.T) {
	if len(MapRows) != len(mazeMap) || MapRows[0] != mazeMap[0] || &MapRows[0] != &mazeMap[0] {
		t.Fatal("tests must run on mazeMap; MapRows was changed before the tests ran")
	}
}

// checkMap returns a list of problems with a map, empty if it is playable.
func checkMap(rows []string) []string {
	var problems []string
	if len(rows) < 3 || len(rows[0]) < 3 {
		return []string{"map is too small"}
	}
	H, W := len(rows), len(rows[0])
	for r, row := range rows {
		if len(row) != W {
			problems = append(problems, fmt.Sprintf("row %d has a different length (not rectangular)", r))
		}
		for c, ch := range row {
			if ch != '#' && ch != '.' {
				problems = append(problems, fmt.Sprintf("unknown tile %q at row %d col %d", ch, r, c))
			}
			edge := r == 0 || r == H-1 || c == 0 || c == W-1
			if edge && ch != '#' {
				problems = append(problems, fmt.Sprintf("hole in the outer wall at row %d col %d", r, c))
			}
		}
	}
	if len(problems) > 0 {
		return problems
	}

	// Every floor tile must be reachable from every other (players and bots can't get stuck).
	var floor [][2]int
	for r := 0; r < H; r++ {
		for c := 0; c < W; c++ {
			if rows[r][c] != '#' {
				floor = append(floor, [2]int{r, c})
			}
		}
	}
	if len(floor) < 50 {
		return []string{"fewer than 50 floor tiles: too little room to spawn players apart"}
	}
	seen := map[[2]int]bool{floor[0]: true}
	todo := [][2]int{floor[0]}
	for len(todo) > 0 {
		p := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		for _, d := range [][2]int{{1, 0}, {-1, 0}, {0, 1}, {0, -1}} {
			n := [2]int{p[0] + d[0], p[1] + d[1]}
			if rows[n[0]][n[1]] != '#' && !seen[n] {
				seen[n] = true
				todo = append(todo, n)
			}
		}
	}
	if len(seen) != len(floor) {
		problems = append(problems, fmt.Sprintf("%d floor tiles can't be reached", len(floor)-len(seen)))
	}
	return problems
}

func TestEveryMapIsPlayable(t *testing.T) {
	for name, rows := range maps {
		for _, p := range checkMap(rows) {
			t.Errorf("map %q: %s", name, p)
		}
	}
}

// The checker must actually catch broken maps, or the test above proves nothing.
func TestCheckMapCatchesBrokenMaps(t *testing.T) {
	big := strings.Repeat(".", 10)
	walled := func(inner ...string) []string {
		rows := []string{strings.Repeat("#", len(inner[0])+2)}
		for _, r := range inner {
			rows = append(rows, "#"+r+"#")
		}
		return append(rows, rows[0])
	}
	cases := map[string][]string{
		"ragged":      {"#####", "#..#", "#####"},
		"hole":        {"#####", "#....", "#####"},
		"unknown":     walled(big, big, big, big, big, "....x.....", big),
		"too small":   walled("....", "...."),
		"unreachable": walled(big, big, big, "##########", big, big, big),
	}
	for name, rows := range cases {
		if len(checkMap(rows)) == 0 {
			t.Errorf("%s map was accepted", name)
		}
	}
}

// The plaza is meant to be fair: mirrored left-right and top-bottom.
func TestPlazaIsSymmetric(t *testing.T) {
	H, W := len(plazaMap), len(plazaMap[0])
	for r := 0; r < H; r++ {
		for c := 0; c < W; c++ {
			ch := plazaMap[r][c]
			if plazaMap[r][W-1-c] != ch || plazaMap[H-1-r][c] != ch {
				t.Fatalf("plaza is not mirrored at row %d col %d", r, c)
			}
		}
	}
}

func TestSelectMap(t *testing.T) {
	for in, want := range map[string]string{"": "plaza", "plaza": "plaza", " Maze ": "maze"} {
		name, rows, err := selectMap(in)
		if err != nil || name != want || &rows[0] != &maps[want][0] {
			t.Errorf("selectMap(%q) = %q, err %v; want %q", in, name, err, want)
		}
	}
	if _, _, err := selectMap("dust"); err == nil || !strings.Contains(err.Error(), "maze, plaza") {
		t.Errorf("unknown map should be an error listing the choices, got %v", err)
	}
}
