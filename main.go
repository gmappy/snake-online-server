package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"log"
	mrand "math/rand"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

const (
	boardW = 30
	boardH = 20
	tickRate = 100 * time.Millisecond
	countdownLen = 3 * time.Second
	gracePeriod = 15 * time.Second
)

type Point struct { X int `json:"x"`; Y int `json:"y"` }
type Direction string
const ( Up Direction = "UP"; Down Direction = "DOWN"; Left Direction = "LEFT"; Right Direction = "RIGHT" )

type wireMessage struct {
	Type string `json:"type"`
	RoomCode string `json:"roomCode"`
	DisplayName string `json:"displayName"`
	PlayerToken string `json:"playerToken"`
	Sequence uint64 `json:"sequence"`
	Direction Direction `json:"direction"`
	ClientTime int64 `json:"clientTime"`
}
type Client struct {
	conn *websocket.Conn
	send chan any
	done chan struct{}
	room *Room
	player *Player
	once sync.Once
}
type Player struct {
	ID string
	Token string
	Name string
	Slot int
	Body []Point
	Direction Direction
	Score int
	Alive bool
	Connected bool
	DisconnectedAt time.Time
	LastSequence uint64
	LastInputAt time.Time
	client *Client
}
type Room struct {
	mu sync.Mutex
	code string
	players [2]*Player
	food Point
	tick uint64
	status string
	startAt time.Time
	winner int
	finished bool
}
type Hub struct {
	mu sync.Mutex
	rooms map[string]*Room
	quickWaiter *Client
}
type GameServer struct { hub *Hub; upgrader websocket.Upgrader }

func main() {
	allowed := strings.Split(os.Getenv("ALLOWED_ORIGINS"), ",")
	s := &GameServer{hub:&Hub{rooms:map[string]*Room{}}, upgrader:websocket.Upgrader{
		ReadBufferSize:4096, WriteBufferSize:4096,
		CheckOrigin:func(r *http.Request) bool {
			origin:=r.Header.Get("Origin")
			if origin=="" { return true }
			for _, v:=range allowed { if strings.EqualFold(strings.TrimSpace(v),origin) && strings.TrimSpace(v)!="" { return true } }
			return false
		},
	}}
	mux:=http.NewServeMux()
	mux.HandleFunc("/healthz",func(w http.ResponseWriter,_ *http.Request){ w.Header().Set("Content-Type","application/json"); _,_=w.Write([]byte(`{"ok":true,"service":"snake-online-server"}`)) })
	mux.HandleFunc("/ws",s.handleWebSocket)
	port:=os.Getenv("PORT"); if port=="" { port="8080" }
	log.Printf("Snake Online listening on :%s",port)
	log.Fatal(http.ListenAndServe(":"+port,mux))
}
func (s *GameServer) handleWebSocket(w http.ResponseWriter,r *http.Request) {
	conn,err:=s.upgrader.Upgrade(w,r,nil); if err!=nil{return}
	c:=&Client{conn:conn,send:make(chan any,64),done:make(chan struct{})}
	go c.writePump(); c.readPump(s)
}
func (c *Client) readPump(s *GameServer) {
	defer func(){s.disconnect(c);c.close()}()
	c.conn.SetReadLimit(4096); _=c.conn.SetReadDeadline(time.Now().Add(60*time.Second))
	c.conn.SetPongHandler(func(string)error{return c.conn.SetReadDeadline(time.Now().Add(60*time.Second))})
	for {
		_,b,err:=c.conn.ReadMessage(); if err!=nil{return}
		var m wireMessage
		if json.Unmarshal(b,&m)!=nil { c.sendJSON(map[string]any{"type":"error","code":"BAD_JSON","message":"Message must be valid JSON."});continue }
		s.handleMessage(c,m)
	}
}
func (c *Client) writePump() {
	t:=time.NewTicker(25*time.Second); defer t.Stop(); defer c.close()
	for { select {
	case m:=<-c.send:
		_=c.conn.SetWriteDeadline(time.Now().Add(5*time.Second)); if err:=c.conn.WriteJSON(m);err!=nil{return}
	case <-c.done:return
	case <-t.C:
		_=c.conn.SetWriteDeadline(time.Now().Add(5*time.Second)); if c.conn.WriteMessage(websocket.PingMessage,nil)!=nil{return}
	} }
}
func (c *Client) sendJSON(v any) { select { case <-c.done:return; case c.send<-v: default:c.close() } }
func (c *Client) close(){c.once.Do(func(){close(c.done);_=c.conn.Close()})}
func (s *GameServer) handleMessage(c *Client,m wireMessage) {
	switch m.Type {
	case "create_room": s.createRoom(c,cleanName(m.DisplayName))
	case "join_room": s.joinRoom(c,strings.ToUpper(strings.TrimSpace(m.RoomCode)),cleanName(m.DisplayName))
	case "quick_match": s.quickMatch(c,cleanName(m.DisplayName))
	case "input": s.handleInput(c,m)
	case "ping": c.sendJSON(map[string]any{"type":"pong","clientTime":m.ClientTime,"serverTime":time.Now().UnixMilli()})
	default:c.sendJSON(map[string]any{"type":"error","code":"UNKNOWN_MESSAGE","message":"Unsupported message type."})
	}
}
func cleanName(n string)string { n=strings.TrimSpace(n);if n==""{return "PLAYER"};r:=[]rune(n);if len(r)>14{n=string(r[:14])};return n }
func (s *GameServer) createRoom(c *Client,name string) {
	if c.room!=nil { c.sendJSON(errMsg("ALREADY_IN_ROOM","Leave the current room first."));return }
	code,err:=randomCode(6);if err!=nil{c.sendJSON(errMsg("SERVER_ERROR","Could not create room."));return}
	p,err:=newPlayer(name,1,c);if err!=nil{c.sendJSON(errMsg("SERVER_ERROR","Could not create player."));return}
	r:=&Room{code:code,status:"waiting",food:Point{15,10}};r.players[0]=p
	c.room,c.player=r,p
	s.hub.mu.Lock();s.hub.rooms[code]=r;s.hub.mu.Unlock()
	c.sendJSON(map[string]any{"type":"room_created","roomCode":code,"playerId":p.ID,"playerSlot":1,"playerToken":p.Token})
	s.broadcastRoom(r);go r.run(s)
}
func (s *GameServer) joinRoom(c *Client,code,name string) {
	if c.room!=nil {c.sendJSON(errMsg("ALREADY_IN_ROOM","Leave the current room first."));return}
	s.hub.mu.Lock();r:=s.hub.rooms[code];s.hub.mu.Unlock()
	if r==nil {c.sendJSON(errMsg("ROOM_NOT_FOUND","That room does not exist."));return}
	p,err:=newPlayer(name,2,c);if err!=nil{c.sendJSON(errMsg("SERVER_ERROR","Could not create player."));return}
	r.mu.Lock()
	if r.players[1]!=nil||r.finished {r.mu.Unlock();c.sendJSON(errMsg("ROOM_FULL","That room is full or finished."));return}
	r.players[1]=p;r.status="countdown";r.startAt=time.Now().Add(countdownLen);c.room,c.player=r,p
	r.mu.Unlock()
	c.sendJSON(map[string]any{"type":"room_joined","roomCode":code,"playerId":p.ID,"playerSlot":2,"playerToken":p.Token});s.broadcastRoom(r)
}
func (s *GameServer) quickMatch(c *Client,name string) {
	if c.room!=nil {c.sendJSON(errMsg("ALREADY_IN_ROOM","Leave the current room first."));return}
	s.hub.mu.Lock()
	wait:=s.hub.quickWaiter
	if wait==nil||wait==c||wait.room==nil {
		s.hub.quickWaiter=c;s.hub.mu.Unlock();s.createRoom(c,name);return
	}
	s.hub.quickWaiter=nil;code:=wait.room.code;s.hub.mu.Unlock();s.joinRoom(c,code,name)
}
func newPlayer(name string,slot int,c *Client)(*Player,error) {
	id,e:=randomHex(12);if e!=nil{return nil,e};token,e:=randomHex(32);if e!=nil{return nil,e}
	return &Player{ID:id,Token:token,Name:name,Slot:slot,Alive:true,Connected:true,client:c},nil
}
func randomHex(n int)(string,error){b:=make([]byte,n);if _,e:=rand.Read(b);e!=nil{return "",e};return hex.EncodeToString(b),nil}
func randomCode(n int)(string,error){const a="ABCDEFGHJKLMNPQRSTUVWXYZ23456789";b:=make([]byte,n);if _,e:=rand.Read(b);e!=nil{return "",e};for i:=range b{b[i]=a[int(b[i])%len(a)]};return string(b),nil}
func errMsg(code,msg string)map[string]any{return map[string]any{"type":"error","code":code,"message":msg}}
func (s *GameServer) handleInput(c *Client,m wireMessage) {
	if c.room==nil||c.player==nil {c.sendJSON(errMsg("NOT_IN_ROOM","Join a room before sending controls."));return}
	r,p:=c.room,c.player;r.mu.Lock();defer r.mu.Unlock()
	if m.PlayerToken==""||m.PlayerToken!=p.Token {c.sendJSON(errMsg("BAD_TOKEN","Player session token is invalid."));return}
	if m.Sequence<=p.LastSequence||time.Since(p.LastInputAt)<25*time.Millisecond{return}
	if !validDirection(m.Direction)||opposite(p.Direction,m.Direction){return}
	p.LastSequence=m.Sequence;p.LastInputAt=time.Now();p.Direction=m.Direction
}
func (s *GameServer) disconnect(c *Client) {
	if c.player==nil||c.room==nil{return}
	r:=c.room;r.mu.Lock();if c.player.Connected{c.player.Connected=false;c.player.DisconnectedAt=time.Now()};r.mu.Unlock();s.broadcastRoom(r)
	s.hub.mu.Lock();if s.hub.quickWaiter==c{s.hub.quickWaiter=nil};s.hub.mu.Unlock()
}
func (s *GameServer) broadcastRoom(r *Room) {
	r.mu.Lock();defer r.mu.Unlock()
	ps:=[]map[string]any{}
	for _,p:=range r.players{if p!=nil{ps=append(ps,map[string]any{"slot":p.Slot,"name":p.Name,"connected":p.Connected,"ready":p.Connected})}}
	msg:=map[string]any{"type":"room_state","roomCode":r.code,"players":ps,"status":r.status}
	for _,p:=range r.players{if p!=nil&&p.client!=nil&&p.Connected{p.client.sendJSON(msg)}}
}
func (r *Room) run(s *GameServer) {
	t:=time.NewTicker(tickRate);defer t.Stop()
	for range t.C {
		r.mu.Lock();if r.finished{r.mu.Unlock();return}
		started:=false
		if r.status=="countdown"&&!time.Now().Before(r.startAt){r.resetGame();r.status="playing";started=true}
		if r.status=="playing"{r.step()}
		if r.status=="playing"||r.status=="countdown"||r.status=="finished"{r.broadcastGameLocked()}
		over:=r.status=="finished";winner:=r.winner;scores:=[]int{0,0}
		for i,p:=range r.players{if p!=nil{scores[i]=p.Score}}
		r.mu.Unlock()
		if started{s.broadcastRoom(r)}
		if over {
			wid:="";if winner>0&&r.players[winner-1]!=nil{wid=r.players[winner-1].ID}
			msg:=map[string]any{"type":"match_over","winnerId":wid,"winnerSlot":winner,"finalScores":scores,"reason":"collision"}
			r.mu.Lock();for _,p:=range r.players{if p!=nil&&p.client!=nil&&p.Connected{p.client.sendJSON(msg)}};r.mu.Unlock()
			s.hub.mu.Lock();delete(s.hub.rooms,r.code);s.hub.mu.Unlock();return
		}
	}
}
func (r *Room) resetGame() {
	r.tick=0;r.food=Point{15,10}
	r.players[0].Body=[]Point{{6,8},{5,8},{4,8}};r.players[0].Direction=Right
	r.players[1].Body=[]Point{{23,11},{24,11},{25,11}};r.players[1].Direction=Left
	for _,p:=range r.players{p.Score=0;p.Alive=true}
}
func (r *Room) step() {
	r.tick++;heads:=make([]Point,2);eat:=[2]bool{};dead:=[2]bool{}
	for i,p:=range r.players {
		if p==nil||!p.Alive{continue}
		if !p.Connected&&time.Since(p.DisconnectedAt)>gracePeriod{dead[i]=true;continue}
		d:=directionDelta(p.Direction);heads[i]=Point{p.Body[0].X+d.X,p.Body[0].Y+d.Y};eat[i]=heads[i]==r.food;h:=heads[i]
		if h.X<0||h.X>=boardW||h.Y<0||h.Y>=boardH{dead[i]=true;continue}
		for j,v:=range p.Body{if j==len(p.Body)-1&&!eat[i]{continue};if h==v{dead[i]=true}}
		o:=r.players[1-i];if o!=nil&&o.Alive{for j,v:=range o.Body{if j==len(o.Body)-1&&!eat[1-i]{continue};if h==v{dead[i]=true}}}
	}
	if r.players[0].Alive&&r.players[1].Alive&&(heads[0]==heads[1]||(heads[0]==r.players[1].Body[0]&&heads[1]==r.players[0].Body[0])){dead[0],dead[1]=true,true}
	for i,p:=range r.players{if p==nil||!p.Alive{continue};if dead[i]{p.Alive=false;continue};p.Body=append([]Point{heads[i]},p.Body...);if eat[i]{p.Score++}else{p.Body=p.Body[:len(p.Body)-1]}}
	if eat[0]||eat[1]{r.spawnFood()}
	alive:=0;r.winner=0;for _,p:=range r.players{if p!=nil&&p.Alive{alive++;r.winner=p.Slot}}
	if alive<=1{r.status="finished";r.finished=true;if alive==0{r.winner=0}}
}
func (r *Room) spawnFood() {
	empty:=[]Point{}
	for y:=0;y<boardH;y++{for x:=0;x<boardW;x++{v:=Point{x,y};used:=false;for _,p:=range r.players{if p!=nil{for _,b:=range p.Body{if b==v{used=true;break}}}};if !used{empty=append(empty,v)}}}
	if len(empty)>0{r.food=empty[mrand.Intn(len(empty))]}
}
func (r *Room) broadcastGameLocked() {
	ps:=[]map[string]any{};for _,p:=range r.players{if p!=nil{ps=append(ps,map[string]any{"slot":p.Slot,"body":p.Body,"direction":p.Direction,"score":p.Score,"alive":p.Alive})}}
	cd:=0;if r.status=="countdown"{cd=int(time.Until(r.startAt).Seconds())+1}
	msg:=map[string]any{"type":"game_state","tick":r.tick,"serverTime":time.Now().UnixMilli(),"arena":map[string]int{"width":boardW,"height":boardH},"players":ps,"food":r.food,"status":r.status,"countdown":cd,"winnerSlot":r.winner}
	for _,p:=range r.players{if p!=nil&&p.client!=nil&&p.Connected{p.client.sendJSON(msg)}}
}
func validDirection(d Direction)bool{return d==Up||d==Down||d==Left||d==Right}
func opposite(a,b Direction)bool{return (a==Up&&b==Down)||(a==Down&&b==Up)||(a==Left&&b==Right)||(a==Right&&b==Left)}
func directionDelta(d Direction)Point{switch d{case Up:return Point{Y:-1};case Down:return Point{Y:1};case Left:return Point{X:-1};default:return Point{X:1}}}
func validateTurn(a,b Direction)error{if !validDirection(b)||opposite(a,b){return errInvalidDirection};return nil}
var errInvalidDirection = &directionError{}
type directionError struct{}
func (*directionError) Error()string{return "invalid direction"}
