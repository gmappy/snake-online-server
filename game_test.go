package main

import "testing"

func TestDirectionValidation(t *testing.T) {
	if err := validateTurn(Up, Down); err == nil {
		t.Fatal("expected reverse direction to be rejected")
	}
	if err := validateTurn(Up, Left); err != nil {
		t.Fatalf("valid turn rejected: %v", err)
	}
	if err := validateTurn(Up, Direction("SIDEWAYS")); err == nil {
		t.Fatal("expected unknown direction to be rejected")
	}
}

func TestStepMovesBothPlayers(t *testing.T) {
	r := testRoom()
	r.step()
	if got := r.players[0].Body[0]; got != (Point{7, 8}) {
		t.Fatalf("player 1 head = %+v, want (7,8)", got)
	}
	if got := r.players[1].Body[0]; got != (Point{22, 11}) {
		t.Fatalf("player 2 head = %+v, want (22,11)", got)
	}
	if r.tick != 1 { t.Fatalf("tick = %d, want 1", r.tick) }
}

func TestWallCollisionEndsMatch(t *testing.T) {
	r := testRoom()
	r.players[0].Body = []Point{{29, 8}, {28, 8}}
	r.players[0].Direction = Right
	r.step()
	if r.players[0].Alive { t.Fatal("player 1 should hit the right wall") }
	if r.status != "finished" || r.winner != 2 {
		t.Fatalf("status/winner = %s/%d, want finished/2", r.status, r.winner)
	}
}

func TestFoodIncreasesScoreAndLength(t *testing.T) {
	r := testRoom()
	r.food = Point{7, 8}
	r.step()
	if r.players[0].Score != 1 { t.Fatalf("score = %d, want 1", r.players[0].Score) }
	if len(r.players[0].Body) != 4 { t.Fatalf("length = %d, want 4", len(r.players[0].Body)) }
}

func TestRandomRoomCodeFormat(t *testing.T) {
	code, err := randomCode(6)
	if err != nil { t.Fatal(err) }
	if len(code) != 6 { t.Fatalf("code length = %d, want 6", len(code)) }
}

func testRoom() *Room {
	r := &Room{code:"TEST42", status:"playing", food:Point{15,10}}
	r.players[0] = &Player{ID:"p1", Slot:1, Alive:true, Connected:true, Body:[]Point{{6,8},{5,8},{4,8}}, Direction:Right}
	r.players[1] = &Player{ID:"p2", Slot:2, Alive:true, Connected:true, Body:[]Point{{23,11},{24,11},{25,11}}, Direction:Left}
	return r
}
