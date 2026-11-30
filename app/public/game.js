// game.js: the 3D client. It draws what the server says and sends what you press.
// It never decides anything about the game: no hit checks, no codes it wasn't sent.

(() => {
  const $ = id => document.getElementById(id);
  const EYE = 0.55;            // camera height in tiles
  const TURN_KEYS = 2.6;       // radians per second with arrow keys
  const MOUSE = 0.0025;        // radians per pixel of mouse movement

  let ws, myId = 0, digits = 3, mapRows = [], mazeBuilt = false, inputTimer = null;
  let yaw = 0, typed = "", lockedMs = 0, lastMsgText = "";
  let dead = false, deathRemainingMs = 0, deathReceivedAt = 0;
  const keys = {};
  const camPos = { x: 1.5, y: 1.5 }, camTarget = { x: 1.5, y: 1.5 };

  // ---------- three.js scene ----------
  const renderer = new THREE.WebGLRenderer({ antialias: true });
  renderer.setPixelRatio(Math.min(devicePixelRatio, 2));
  document.body.prepend(renderer.domElement);
  const scene = new THREE.Scene();
  scene.background = new THREE.Color(0x14111f);
  scene.fog = new THREE.Fog(0x14111f, 4, 20);
  const camera = new THREE.PerspectiveCamera(75, 1, 0.05, 100);
  scene.add(new THREE.HemisphereLight(0xfff1d6, 0x2a2340, 0.9));
  const sun = new THREE.DirectionalLight(0xffffff, 0.5); sun.position.set(5, 10, 3); scene.add(sun);

  // Keep the SIDEWAYS view at 90 degrees on any screen shape. A fixed 75-degree vertical view on a wide
  // screen is ~107 degrees sideways, which stretches walls at the edges and makes them "swim" when you turn.
  const H_FOV = 90;
  function resize() {
    renderer.setSize(innerWidth, innerHeight);
    camera.aspect = innerWidth / innerHeight;
    const v = 2 * Math.atan(Math.tan((H_FOV * Math.PI / 180) / 2) / camera.aspect) * 180 / Math.PI;
    camera.fov = Math.min(80, v);
    camera.updateProjectionMatrix();
  }
  addEventListener("resize", resize); resize();

  function canvasTexture(w, h, paint) {
    const c = document.createElement("canvas"); c.width = w; c.height = h;
    paint(c.getContext("2d"), w, h);
    const t = new THREE.CanvasTexture(c); t.anisotropy = 4; return t;
  }

  function buildMaze(rows) {
    const H = rows.length, W = rows[0].length;
    const floorTex = canvasTexture(64, 64, (g) => { g.fillStyle = "#2b2442"; g.fillRect(0, 0, 64, 64); g.fillStyle = "#332b4f"; g.fillRect(0, 0, 32, 32); g.fillRect(32, 32, 32, 32); });
    floorTex.wrapS = floorTex.wrapT = THREE.RepeatWrapping; floorTex.repeat.set(W, H); floorTex.magFilter = THREE.NearestFilter;
    const floor = new THREE.Mesh(new THREE.PlaneGeometry(W, H), new THREE.MeshLambertMaterial({ map: floorTex }));
    floor.rotation.x = -Math.PI / 2; floor.position.set(W / 2, 0, H / 2); scene.add(floor);
    // a dark ceiling at the top of the walls, so walls don't look like floating slabs against the sky
    const ceil = new THREE.Mesh(new THREE.PlaneGeometry(W, H), new THREE.MeshBasicMaterial({ color: 0x1b1630 }));
    ceil.rotation.x = Math.PI / 2; ceil.position.set(W / 2, 1.3, H / 2); scene.add(ceil);
    const box = new THREE.BoxGeometry(1, 1.3, 1);
    // Bricks drawn on a canvas: a plain single-colour wall gives your eyes nothing to track when you turn.
    const mats = ["#6c5ba7", "#7d69bd", "#5f4f99"].map(c => {
      const t = canvasTexture(128, 128, (g, w, h) => {
        g.fillStyle = c; g.fillRect(0, 0, w, h);
        g.strokeStyle = "rgba(20,17,31,0.45)"; g.lineWidth = 4;
        for (let y = 0; y <= h; y += 32) { g.beginPath(); g.moveTo(0, y); g.lineTo(w, y); g.stroke(); }
        for (let y = 0; y < h; y += 32) for (let x = (y / 32) % 2 ? 32 : 0; x < w; x += 64) { g.beginPath(); g.moveTo(x, y); g.lineTo(x, y + 32); g.stroke(); }
      });
      return new THREE.MeshLambertMaterial({ map: t });
    });
    rows.forEach((row, r) => [...row].forEach((ch, c) => {
      if (ch !== "#") return;
      const m = new THREE.Mesh(box, mats[(r * 7 + c * 3) % 3]); m.position.set(c + 0.5, 0.65, r + 0.5); scene.add(m);
    }));
  }

  // ---------- players ----------
  const others = new Map(); // id -> { group, codeSprite, x, y, yaw, tx, ty, tyaw, seen }
  const codeTextures = new Map();
  function codeTexture(code) {
    if (!codeTextures.has(code)) codeTextures.set(code, canvasTexture(256, 128, (g, w, h) => {
      g.fillStyle = "#fff6e0"; g.beginPath(); g.roundRect ? g.roundRect(8, 8, w - 16, h - 16, 24) : g.rect(8, 8, w - 16, h - 16); g.fill();
      g.lineWidth = 8; g.strokeStyle = "#ff9f43"; g.stroke();
      g.fillStyle = "#1d1a2b"; g.font = "bold 84px Trebuchet MS, sans-serif"; g.textAlign = "center"; g.textBaseline = "middle"; g.fillText(code, w / 2, h / 2 + 4);
    }));
    return codeTextures.get(code);
  }
  function nameSprite(name) {
    const tex = canvasTexture(256, 64, (g, w, h) => { g.font = "bold 36px Trebuchet MS, sans-serif"; g.textAlign = "center"; g.textBaseline = "middle"; g.fillStyle = "#b9b2d6"; g.fillText(name, w / 2, h / 2); });
    const s = new THREE.Sprite(new THREE.SpriteMaterial({ map: tex, transparent: true, depthWrite: false })); s.scale.set(0.8, 0.2, 1); return s;
  }
  function makeBlob(p) {
    const g = new THREE.Group();
    const color = new THREE.Color().setHSL(((p.id * 67) % 360) / 360, 0.7, 0.62);
    const body = new THREE.Mesh(new THREE.SphereGeometry(0.3, 24, 16), new THREE.MeshLambertMaterial({ color }));
    body.scale.set(1, 1.15, 1); body.position.y = 0.34; g.add(body);
    const white = new THREE.MeshBasicMaterial({ color: 0xffffff }), black = new THREE.MeshBasicMaterial({ color: 0x111111 });
    const pupils = [];
    for (const side of [-1, 1]) {   // googly eyes on the front (+x in the group's own space)
      const eye = new THREE.Mesh(new THREE.SphereGeometry(0.075, 12, 8), white); eye.position.set(0.26, 0.42, side * 0.1); g.add(eye);
      const pupil = new THREE.Mesh(new THREE.SphereGeometry(0.035, 8, 6), black); pupil.position.set(0.33, 0.42, side * 0.1); g.add(pupil); pupils.push(pupil);
    }
    const code = new THREE.Sprite(new THREE.SpriteMaterial({ map: codeTexture("000"), depthTest: true }));
    code.scale.set(0.42, 0.21, 1); code.position.set(0.22, 0.72, 0); code.visible = false; g.add(code);
    const label = nameSprite(p.name); label.position.y = 1.0; g.add(label);
    scene.add(g);
    return { group: g, codeSprite: code, pupils, code: "", x: p.x, y: p.y, yaw: p.yaw, tx: p.x, ty: p.y, tyaw: p.yaw, seen: 0 };
  }

  // ---------- network ----------
  function connect() {
    const proto = location.protocol === "https:" ? "wss" : "ws";
    let welcomed = false;
    ws = new WebSocket(proto + "://" + location.host + "/ws");
    ws.onmessage = (e) => {
      const m = JSON.parse(e.data);
      if (m.t === "welcome") {
        welcomed = true;
        myId = m.id; digits = m.digits; mapRows = m.map;
        if (!mazeBuilt) { buildMaze(mapRows); mazeBuilt = true; }
        return;
      }
      if (m.t !== "state") return;
      lastMsgText = e.data;
      const now = performance.now();
      const wasDead = dead;
      dead = m.you.deadMs > 0;
      if (dead) {
        deathRemainingMs = m.you.deadMs;
        deathReceivedAt = now;
        $("deathBy").textContent = m.you.killedBy ? "Tagged by " + m.you.killedBy : "You were tagged";
        if (!wasDead) {
          typed = ""; // don't carry a half-typed guess into the next life
          for (const key of Object.keys(keys)) delete keys[key];
          Object.assign(touchMove, { f: false, b: false, l: false, r: false });
          touches.clear();
        }
      }
      $("death").hidden = !dead;
      camTarget.x = m.you.x; camTarget.y = m.you.y;
      if (m.you.spawns !== lastSpawns) { // (re)spawned: jump there and face the way the server chose
        lastSpawns = m.you.spawns; yaw = m.you.yaw; camPos.x = m.you.x; camPos.y = m.you.y;
      }
      $("mycode").textContent = m.you.code || "---"; $("score").textContent = m.you.score;
      lockedMs = m.you.lockedMs;
      for (const p of m.players) {
        let o = others.get(p.id);
        if (!o) { o = makeBlob(p); others.set(p.id, o); }
        o.tx = p.x; o.ty = p.y; o.tyaw = p.yaw; o.seen = now;
        if ((p.code || "") !== o.code) {
          o.code = p.code || "";
          o.codeSprite.visible = !!p.code;
          if (p.code) { o.codeSprite.material.map = codeTexture(p.code); o.codeSprite.material.needsUpdate = true; }
        }
      }
      for (const ev of m.events || []) feed(ev);
      if (m.board) drawBoard(m.board);
    };
    ws.onclose = () => {
      clearInterval(inputTimer);
      if (!welcomed) {
        $("start").hidden = false;
        checkSession().then(() => setAuthMsg("Session expired or unauthorized. Please log in.", false));
        return;
      }
      feed("Disconnected from the server. Reload to rejoin.");
    };
    clearInterval(inputTimer);
    inputTimer = setInterval(sendInput, 50);
  }
  let lastSpawns = -1;
  function sendInput() {
    if (!ws || ws.readyState !== 1) return;
    ws.send(JSON.stringify({ t: "input", f: !dead && !!(keys.w || keys.arrowup || touchMove.f), b: !dead && !!(keys.s || keys.arrowdown || touchMove.b), l: !dead && !!(keys.a || touchMove.l), r: !dead && !!(keys.d || touchMove.r), yaw }));
  }
  function sendGuess(code) { if (ws && ws.readyState === 1) ws.send(JSON.stringify({ t: "guess", code })); }

  // ---------- HUD ----------
  function feed(text) {
    const d = document.createElement("div"); d.textContent = text; $("feed").prepend(d);
    setTimeout(() => d.remove(), 6000);
    while ($("feed").children.length > 6) $("feed").lastChild.remove();
  }
  function drawBoard(rows) {
    rows.sort((a, b) => b.score - a.score || a.tagged - b.tagged);
    const t = document.createElement("table");
    for (const r of rows) {
      const tr = t.insertRow();
      tr.insertCell().textContent = (r.bot ? "🤖 " : "") + r.name;
      const s = tr.insertCell(); s.textContent = r.score; s.className = "n";
      const g = tr.insertCell(); g.textContent = "tagged " + r.tagged; g.className = "n";
    }
    $("board").replaceChildren(t);
  }
  function drawTyped() {
    const el = $("typed");
    el.textContent = (typed + "_".repeat(digits)).slice(0, digits);
    el.classList.toggle("locked", lockedMs > 0);
  }

  // ---------- input ----------
  function typeDigit(d) {
    if (dead || lockedMs > 0) return;
    typed += d;
    if (typed.length >= digits) { sendGuess(typed); typed = ""; }
  }
  addEventListener("keydown", (e) => {
    if (!$("start").hidden) return;
    const k = e.key.toLowerCase();
    if (/^[0-9]$/.test(e.key)) { typeDigit(e.key); e.preventDefault(); return; }
    if (e.key === "Backspace") { typed = typed.slice(0, -1); e.preventDefault(); return; }
    if (e.key === "`") { $("debug").hidden = !$("debug").hidden; return; }
    keys[k] = true;
  });
  addEventListener("keyup", (e) => { keys[e.key.toLowerCase()] = false; });
  renderer.domElement.addEventListener("click", () => { if (renderer.domElement.requestPointerLock) renderer.domElement.requestPointerLock(); });
  addEventListener("mousemove", (e) => { if (!dead && document.pointerLockElement === renderer.domElement) yaw += e.movementX * MOUSE; });

  // phones: left half drag = move, right half drag = turn, plus a number pad
  const touchMove = { f: false, b: false, l: false, r: false };
  const touches = new Map();
  renderer.domElement.addEventListener("touchstart", (e) => { for (const t of e.changedTouches) touches.set(t.identifier, { x: t.clientX, y: t.clientY, left: t.clientX < innerWidth / 2 }); }, { passive: true });
  renderer.domElement.addEventListener("touchmove", (e) => {
    for (const t of e.changedTouches) {
      const s = touches.get(t.identifier); if (!s) continue;
      if (s.left) { const dx = t.clientX - s.x, dy = t.clientY - s.y; touchMove.f = dy < -15; touchMove.b = dy > 15; touchMove.l = dx < -25; touchMove.r = dx > 25; }
      else { if (!dead) yaw += (t.clientX - s.x) * 0.006; s.x = t.clientX; }
    }
    e.preventDefault();
  }, { passive: false });
  renderer.domElement.addEventListener("touchend", (e) => { for (const t of e.changedTouches) { const s = touches.get(t.identifier); if (s && s.left) Object.assign(touchMove, { f: false, b: false, l: false, r: false }); touches.delete(t.identifier); } });
  [..."1234567890", "⌫"].forEach(d => { const b = document.createElement("button"); b.textContent = d; b.type = "button"; b.addEventListener("click", () => d === "⌫" ? typed = typed.slice(0, -1) : typeDigit(d)); $("pad").appendChild(b); });

  // ---------- auth & start ----------
  let authMode = "login", csrfToken = "";
  function setAuthMsg(text, ok) {
    const el = $("authMsg");
    el.textContent = text || "";
    el.classList.toggle("ok", !!ok);
  }
  function setAuthMode(mode) {
    authMode = mode;
    $("tabLogin").classList.toggle("active", mode === "login");
    $("tabRegister").classList.toggle("active", mode === "register");
    $("authSubmit").textContent = mode === "login" ? "Log in" : "Create account";
    $("authPass").autocomplete = mode === "login" ? "current-password" : "new-password";
    setAuthMsg("", false);
  }
  async function checkSession() {
    try {
      const res = await fetch("/me", { credentials: "same-origin" });
      if (res.ok) {
        const data = await res.json();
        csrfToken = data.csrfToken || "";
        $("loggedUser").textContent = data.username;
        $("hudUser").textContent = data.username;
        $("authBox").hidden = true;
        $("playBox").hidden = false;
        return true;
      }
    } catch (_) {}
    csrfToken = "";
    $("loggedUser").textContent = "";
    $("hudUser").textContent = "---";
    $("authBox").hidden = false;
    $("playBox").hidden = true;
    return false;
  }

  $("tabLogin").addEventListener("click", () => setAuthMode("login"));
  $("tabRegister").addEventListener("click", () => setAuthMode("register"));
  $("authForm").addEventListener("submit", async (e) => {
    e.preventDefault();
    const username = $("authUser").value.trim();
    const password = $("authPass").value;
    setAuthMsg("", false);
    try {
      if (authMode === "register") {
        const regRes = await fetch("/register", {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ username, password }),
        });
        const regData = await regRes.json().catch(() => ({}));
        if (!regRes.ok) { setAuthMsg(regData.error || "Registration failed", false); return; }
      }
      const loginRes = await fetch("/login", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        credentials: "same-origin",
        body: JSON.stringify({ username, password }),
      });
      const loginData = await loginRes.json().catch(() => ({}));
      if (!loginRes.ok) { setAuthMsg(loginData.error || "Login failed", false); return; }
      $("authPass").value = "";
      await checkSession();
    } catch (_) {
      setAuthMsg("Could not reach auth server", false);
    }
  });
  $("logoutBtn").addEventListener("click", async () => {
    await fetch("/logout", {
      method: "POST",
      credentials: "same-origin",
      headers: { "X-CSRF-Token": csrfToken },
    }).catch(() => {});
    await checkSession();
  });
  $("go").addEventListener("click", start);
  function start() { $("start").hidden = true; connect(); }
  checkSession();

  // ---------- render loop ----------
  let last = performance.now(), lastDebug = 0;
  function frame(now) {
    const dt = Math.min(0.05, (now - last) / 1000); last = now;
    if (!dead && keys.arrowleft) yaw -= TURN_KEYS * dt;
    if (!dead && keys.arrowright) yaw += TURN_KEYS * dt;
    if (dead) {
      const ms = Math.max(0, deathRemainingMs - (now - deathReceivedAt));
      $("deathCount").textContent = (ms / 1000).toFixed(1) + "s";
    }
    lockedMs = Math.max(0, lockedMs - dt * 1000);

    // smooth toward the server's positions (the server is the truth)
    const k = 1 - Math.exp(-dt * 14);
    camPos.x += (camTarget.x - camPos.x) * k; camPos.y += (camTarget.y - camPos.y) * k;
    camera.position.set(camPos.x, EYE, camPos.y);
    camera.lookAt(camPos.x + Math.cos(yaw), EYE, camPos.y + Math.sin(yaw));

    for (const [id, o] of others) {
      const visible = now - o.seen < 150; // the server stopped sending them: we can't see them any more
      o.group.visible = visible;
      if (now - o.seen > 3000) { scene.remove(o.group); others.delete(id); continue; }
      o.x += (o.tx - o.x) * k; o.y += (o.ty - o.y) * k;
      const dy = Math.atan2(Math.sin(o.tyaw - o.yaw), Math.cos(o.tyaw - o.yaw)); o.yaw += dy * k;
      o.group.position.set(o.x, Math.abs(Math.sin(now / 160 + id)) * 0.04, o.y);
      o.group.rotation.y = -o.yaw;
      o.pupils.forEach((p, i) => { p.position.z = (i ? 1 : -1) * 0.1 + Math.sin(now / 90 + i * 2 + id) * 0.02; p.position.y = 0.42 + Math.cos(now / 110 + i + id) * 0.02; });
    }

    drawTyped();
    if (!$("debug").hidden && now - lastDebug > 250) { lastDebug = now; try { $("debug").textContent = JSON.stringify(JSON.parse(lastMsgText), null, 1); } catch (_) {} }
    renderer.render(scene, camera);
    requestAnimationFrame(frame);
  }
  requestAnimationFrame(frame);
})();

// Register the service worker so the site can be installed as an app (see sw.js).
if ("serviceWorker" in navigator) {
  navigator.serviceWorker.register("/sw.js").catch(err => console.warn("service worker not registered:", err));
}
