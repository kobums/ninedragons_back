package main

import (
	"log"
	"net/http"
	"ninedragons/server"
	"os"
	"path/filepath"
)

func main() {
	// 게임 하나 = 허브 하나 + WS 엔드포인트 하나. 새 게임은 여기에
	// 엔트리 하나만 추가하면 된다.
	hub := server.NewHub()
	ncHub := server.NewNCHub()
	dvHub := server.NewDVHub()
	stHub := server.NewSTHub()
	jhHub := server.NewJHHub()
	gsHub := server.NewGSHub()
	qdHub := server.NewQDHub()
	otHub := server.NewOTHub()
	lcHub := server.NewLCHub()
	csHub := server.NewCSHub()
	tcHub := server.NewTCHub()
	mtHub := server.NewMTHub()
	sfHub := server.NewSFHub()
	spHub := server.NewSPHub()
	avHub := server.NewAVHub()
	lvHub := server.NewLVHub()
	omHub := server.NewOMHub()
	skHub := server.NewSKHub()
	cnHub := server.NewCNHub()
	ytHub := server.NewYTHub()
	ipHub := server.NewIPHub()
	ntHub := server.NewNTHub()
	vgHub := server.NewVGHub()
	cpHub := server.NewCPHub()
	nmHub := server.NewNMHub()
	ccHub := server.NewCCHub()
	crHub := server.NewCRHub()
	idHub := server.NewIDHub()
	dmHub := server.NewDMHub()
	krHub := server.NewKRHub()
	kgHub := server.NewKGHub()
	cwHub := server.NewCWHub()
	joHub := server.NewJOHub()
	seHub := server.NewSEHub()
	ekHub := server.NewEKHub()
	miHub := server.NewMIHub()
	rfHub := server.NewRFHub()
	sbHub := server.NewSBHub()
	slHub := server.NewSLHub()
	azHub := server.NewAZHub()
	ctHub := server.NewCTHub()
	suHub := server.NewSUHub()
	bgHub := server.NewBGHub()
	rrHub := server.NewRRHub()
	ruHub := server.NewRUHub()
	bzHub := server.NewBZHub()
	ckHub := server.NewCKHub()
	ocHub := server.NewOCHub()
	smHub := server.NewSMHub()
	nbHub := server.NewNBHub()
	rvHub := server.NewRVHub()

	endpoints := []struct {
		name    string
		path    string
		run     func()
		handler http.HandlerFunc
	}{
		{"Nine Dragons", "/ws", hub.Run,
			func(w http.ResponseWriter, r *http.Request) { server.ServeWs(hub, w, r) }},
		{"Number Change", "/ws/numberchange", ncHub.Run,
			func(w http.ResponseWriter, r *http.Request) { server.ServeNCWs(ncHub, w, r) }},
		{"DaVinci Code", "/ws/davinci", dvHub.Run,
			func(w http.ResponseWriter, r *http.Request) { server.ServeDVWs(dvHub, w, r) }},
		{"Schotten Totten", "/ws/schottentotten", stHub.Run,
			func(w http.ResponseWriter, r *http.Request) { server.ServeSTWs(stHub, w, r) }},
		{"Jekyll vs Hyde", "/ws/jekyllhyde", jhHub.Run,
			func(w http.ResponseWriter, r *http.Request) { server.ServeJHWs(jhHub, w, r) }},
		{"Geister", "/ws/geister", gsHub.Run,
			func(w http.ResponseWriter, r *http.Request) { server.ServeGSWs(gsHub, w, r) }},
		{"Quoridor", "/ws/quoridor", qdHub.Run,
			func(w http.ResponseWriter, r *http.Request) { server.ServeQDWs(qdHub, w, r) }},
		{"Onitama", "/ws/onitama", otHub.Run,
			func(w http.ResponseWriter, r *http.Request) { server.ServeOTWs(otHub, w, r) }},
		{"Lost Cities", "/ws/lostcities", lcHub.Run,
			func(w http.ResponseWriter, r *http.Request) { server.ServeLCWs(lcHub, w, r) }},
		{"Can't Stop", "/ws/cantstop", csHub.Run,
			func(w http.ResponseWriter, r *http.Request) { server.ServeCSWs(csHub, w, r) }},
		{"Tichu", "/ws/tichu", tcHub.Run,
			func(w http.ResponseWriter, r *http.Request) { server.ServeTCWs(tcHub, w, r) }},
		{"Mighty", "/ws/mighty", mtHub.Run,
			func(w http.ResponseWriter, r *http.Request) { server.ServeMTWs(mtHub, w, r) }},
		{"Skyfall", "/ws/skyfall", sfHub.Run,
			func(w http.ResponseWriter, r *http.Request) { server.ServeSFWs(sfHub, w, r) }},
		{"Spyfall", "/ws/spyfall", spHub.Run,
			func(w http.ResponseWriter, r *http.Request) { server.ServeSPWs(spHub, w, r) }},
		{"Avalon", "/ws/avalon", avHub.Run,
			func(w http.ResponseWriter, r *http.Request) { server.ServeAVWs(avHub, w, r) }},
		{"Love Letter", "/ws/loveletter", lvHub.Run,
			func(w http.ResponseWriter, r *http.Request) { server.ServeLVWs(lvHub, w, r) }},
		{"Omok", "/ws/omok", omHub.Run,
			func(w http.ResponseWriter, r *http.Request) { server.ServeOMWs(omHub, w, r) }},
		{"Skull", "/ws/skull", skHub.Run,
			func(w http.ResponseWriter, r *http.Request) { server.ServeSKWs(skHub, w, r) }},
		{"Codenames", "/ws/codenames", cnHub.Run,
			func(w http.ResponseWriter, r *http.Request) { server.ServeCNWs(cnHub, w, r) }},
		{"Yacht Dice", "/ws/yacht", ytHub.Run,
			func(w http.ResponseWriter, r *http.Request) { server.ServeYTWs(ytHub, w, r) }},
		{"Indian Poker", "/ws/indianpoker", ipHub.Run,
			func(w http.ResponseWriter, r *http.Request) { server.ServeIPWs(ipHub, w, r) }},
		{"No Thanks", "/ws/nothanks", ntHub.Run,
			func(w http.ResponseWriter, r *http.Request) { server.ServeNTWs(ntHub, w, r) }},
		{"Las Vegas", "/ws/lasvegas", vgHub.Run,
			func(w http.ResponseWriter, r *http.Request) { server.ServeVGWs(vgHub, w, r) }},
		{"Coup", "/ws/coup", cpHub.Run,
			func(w http.ResponseWriter, r *http.Request) { server.ServeCPWs(cpHub, w, r) }},
		{"6 Nimmt", "/ws/nimmt", nmHub.Run,
			func(w http.ResponseWriter, r *http.Request) { server.ServeNMWs(nmHub, w, r) }},
		{"Ciao Ciao", "/ws/ciaociao", ccHub.Run,
			func(w http.ResponseWriter, r *http.Request) { server.ServeCCWs(ccHub, w, r) }},
		{"Cockroach Poker", "/ws/cockroach", crHub.Run,
			func(w http.ResponseWriter, r *http.Request) { server.ServeCRWs(crHub, w, r) }},
		{"Insider", "/ws/insider", idHub.Run,
			func(w http.ResponseWriter, r *http.Request) { server.ServeIDWs(idHub, w, r) }},
		{"Dalmuti", "/ws/dalmuti", dmHub.Run,
			func(w http.ResponseWriter, r *http.Request) { server.ServeDMWs(dmHub, w, r) }},
		{"No Touch Kraken", "/ws/kraken", krHub.Run,
			func(w http.ResponseWriter, r *http.Request) { server.ServeKRWs(krHub, w, r) }},
		{"Skull King", "/ws/skullking", kgHub.Run,
			func(w http.ResponseWriter, r *http.Request) { server.ServeKGWs(kgHub, w, r) }},
		{"The Crew", "/ws/crew", cwHub.Run,
			func(w http.ResponseWriter, r *http.Request) { server.ServeCWWs(cwHub, w, r) }},
		{"Just One", "/ws/justone", joHub.Run,
			func(w http.ResponseWriter, r *http.Request) { server.ServeJOWs(joHub, w, r) }},
		{"Set", "/ws/set", seHub.Run,
			func(w http.ResponseWriter, r *http.Request) { server.ServeSEWs(seHub, w, r) }},
		{"Exploding Kittens", "/ws/kittens", ekHub.Run,
			func(w http.ResponseWriter, r *http.Request) { server.ServeEKWs(ekHub, w, r) }},
		{"The Mind", "/ws/mind", miHub.Run,
			func(w http.ResponseWriter, r *http.Request) { server.ServeMIWs(miHub, w, r) }},
		{"Coup Reformation", "/ws/reformation", rfHub.Run,
			func(w http.ResponseWriter, r *http.Request) { server.ServeRFWs(rfHub, w, r) }},
		{"Saboteur", "/ws/saboteur", sbHub.Run,
			func(w http.ResponseWriter, r *http.Request) { server.ServeSBWs(sbHub, w, r) }},
		{"Splendor", "/ws/splendor", slHub.Run,
			func(w http.ResponseWriter, r *http.Request) { server.ServeSLWs(slHub, w, r) }},
		{"Azul", "/ws/azul", azHub.Run,
			func(w http.ResponseWriter, r *http.Request) { server.ServeAZWs(azHub, w, r) }},
		{"Citadels", "/ws/citadels", ctHub.Run,
			func(w http.ResponseWriter, r *http.Request) { server.ServeCTWs(ctHub, w, r) }},
		{"Startups", "/ws/startups", suHub.Run,
			func(w http.ResponseWriter, r *http.Request) { server.ServeSUWs(suHub, w, r) }},
		{"Bang!", "/ws/bang", bgHub.Run,
			func(w http.ResponseWriter, r *http.Request) { server.ServeBGWs(bgHub, w, r) }},
		{"Ricochet Robots", "/ws/ricochet", rrHub.Run,
			func(w http.ResponseWriter, r *http.Request) { server.ServeRRWs(rrHub, w, r) }},
		{"Rummikub", "/ws/rummikub", ruHub.Run,
			func(w http.ResponseWriter, r *http.Request) { server.ServeRUWs(ruHub, w, r) }},
		{"Bohnanza", "/ws/bohnanza", bzHub.Run,
			func(w http.ResponseWriter, r *http.Request) { server.ServeBZWs(bzHub, w, r) }},
		{"Reversi", "/ws/reversi", rvHub.Run,
			func(w http.ResponseWriter, r *http.Request) { server.ServeRVWs(rvHub, w, r) }},
		{"NumberBaseball", "/ws/numberbaseball", nbHub.Run,
			func(w http.ResponseWriter, r *http.Request) { server.ServeNBWs(nbHub, w, r) }},
		{"Samok", "/ws/samok", smHub.Run,
			func(w http.ResponseWriter, r *http.Request) { server.ServeSMWs(smHub, w, r) }},
		{"OneCard", "/ws/onecard", ocHub.Run,
			func(w http.ResponseWriter, r *http.Request) { server.ServeOCWs(ocHub, w, r) }},
		{"Checkers", "/ws/checkers", ckHub.Run,
			func(w http.ResponseWriter, r *http.Request) { server.ServeCKWs(ckHub, w, r) }},
	}

	// 전적 기록 (JSONL). 경로는 볼륨 마운트 지점 아래로.
	statsPath := os.Getenv("STATS_DB")
	if statsPath == "" {
		statsPath = "stats/matches.jsonl"
	}
	server.InitStats(statsPath)

	// 접속 로그 (JSONL). 기본은 전적 기록과 같은 디렉터리 — 볼륨 마운트를
	// 따로 신경 쓸 필요가 없다.
	visitPath := os.Getenv("VISIT_LOG")
	if visitPath == "" {
		visitPath = filepath.Join(filepath.Dir(statsPath), "visits.jsonl")
	}
	server.InitVisitLog(visitPath)

	// 브라우저 origin 허용 목록 (WebSocket·/stats·/lobby CORS). 미설정 시 기본값 + 경고.
	server.InitAllowedOrigins()

	// VisitNotify: 접속 IP 를 ntfy 로 알린다 (봇·내부 IP·/lobby 폴링 제외).
	http.HandleFunc("/stats", server.VisitNotify(server.StatsHandler))
	http.HandleFunc("/lobby", server.VisitNotify(server.LobbyHandler))

	log.Println("Server starting on :8003")
	for _, ep := range endpoints {
		go ep.run()
		http.HandleFunc(ep.path, server.VisitNotify(ep.handler))
		log.Printf("  - %s: %s", ep.name, ep.path)
	}

	if err := http.ListenAndServe(":8003", nil); err != nil {
		log.Fatal("ListenAndServe: ", err)
	}
}
