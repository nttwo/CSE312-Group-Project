// game.js: the 3D client. It draws what the server says and sends what you press.
// It never decides anything about the game: no hit checks, no codes it wasn't sent.

(() => {
  const $ = id => document.getElementById(id);
  const EYE = 0.55;            // camera height in tiles
  const TURN_KEYS = 2.6;       // radians per second with arrow keys
  const MOUSE = 0.0025;        // radians per pixel of mouse movement
  const READ_AIM_COS = Math.cos(25 * Math.PI / 180);

  let ws, myId = 0, digits = 3, readRange = 6.0, mapRows = [], mazeBuilt = false, inputTimer = null;
  let yaw = 0, typed = "", lockedMs = 0, lastMsgText = "";
  let dead = false, deathRemainingMs = 0, deathReceivedAt = 0;
  let prevScore = 0, prevLocked = false, tagPulse = 0;
  const keys = {};
  const camPos = { x: 1.5, y: 1.5 }, camTarget = { x: 1.5, y: 1.5 };

  // ---------- 3D HRTF spatial audio ----------
  let audioCtx = null, masterGain = null, noiseBuf = null, soundEnabled = true;
  function updateSoundBtn() {
    const btn = $("soundBtn");
    if (btn) btn.textContent = soundEnabled ? "Sound: On" : "Sound: Off";
  }
  function initAudio() {
    if (!audioCtx) {
      const AC = window.AudioContext || window.webkitAudioContext;
      if (!AC) return;
      audioCtx = new AC();
      masterGain = audioCtx.createGain();
      masterGain.gain.value = soundEnabled ? 0.55 : 0;
      masterGain.connect(audioCtx.destination);
      const len = Math.floor(audioCtx.sampleRate * 0.25);
      noiseBuf = audioCtx.createBuffer(1, len, audioCtx.sampleRate);
      const ch = noiseBuf.getChannelData(0);
      for (let i = 0; i < len; i++) ch[i] = Math.random() * 2 - 1;
    }
    if (audioCtx.state === "suspended") audioCtx.resume().catch(() => {});
  }
  function updateAudioListener() {
    if (!audioCtx || audioCtx.state !== "running") return;
    const L = audioCtx.listener, t = audioCtx.currentTime;
    const fx = Math.cos(yaw), fz = Math.sin(yaw);
    if (L.positionX) {
      L.positionX.setValueAtTime(camPos.x, t);
      L.positionY.setValueAtTime(EYE, t);
      L.positionZ.setValueAtTime(camPos.y, t);
      L.forwardX.setValueAtTime(fx, t);
      L.forwardY.setValueAtTime(0, t);
      L.forwardZ.setValueAtTime(fz, t);
      L.upX.setValueAtTime(0, t);
      L.upY.setValueAtTime(1, t);
      L.upZ.setValueAtTime(0, t);
    } else if (L.setPosition) {
      L.setPosition(camPos.x, EYE, camPos.y);
      L.setOrientation(fx, 0, fz, 0, 1, 0);
    }
  }
  function makePanner(x, y, z) {
    const p = audioCtx.createPanner();
    p.panningModel = "HRTF";
    p.distanceModel = "inverse";
    p.refDistance = 1.4;
    p.maxDistance = 24;
    p.rolloffFactor = 1.35;
    if (p.positionX) {
      const t = audioCtx.currentTime;
      p.positionX.setValueAtTime(x, t);
      p.positionY.setValueAtTime(y, t);
      p.positionZ.setValueAtTime(z, t);
    } else if (p.setPosition) {
      p.setPosition(x, y, z);
    }
    p.connect(masterGain);
    return p;
  }
  function playTone(freq, freqEnd, dur, type, vol, pos) {
    if (!soundEnabled || !audioCtx || audioCtx.state !== "running") return;
    const t = audioCtx.currentTime;
    const osc = audioCtx.createOscillator();
    const g = audioCtx.createGain();
    osc.type = type || "sine";
    osc.frequency.setValueAtTime(freq, t);
    if (freqEnd && freqEnd !== freq) osc.frequency.exponentialRampToValueAtTime(Math.max(20, freqEnd), t + dur);
    g.gain.setValueAtTime(0.0001, t);
    g.gain.exponentialRampToValueAtTime(vol, t + 0.01);
    g.gain.exponentialRampToValueAtTime(0.0001, t + dur);
    osc.connect(g);
    g.connect(pos ? makePanner(pos.x, pos.h ?? EYE, pos.y) : masterGain);
    osc.start(t);
    osc.stop(t + dur + 0.02);
  }
  function playFootstep(x, y) {
    if (!soundEnabled || !audioCtx || audioCtx.state !== "running" || !noiseBuf) return;
    const t = audioCtx.currentTime;
    const src = audioCtx.createBufferSource();
    src.buffer = noiseBuf;
    const filter = audioCtx.createBiquadFilter();
    filter.type = "bandpass";
    filter.frequency.setValueAtTime(240 + Math.random() * 90, t);
    filter.Q.value = 1.8;
    const g = audioCtx.createGain();
    g.gain.setValueAtTime(0.0001, t);
    g.gain.exponentialRampToValueAtTime(0.16, t + 0.008);
    g.gain.exponentialRampToValueAtTime(0.0001, t + 0.075);
    src.connect(filter);
    filter.connect(g);
    g.connect(makePanner(x, 0.15, y));
    src.start(t);
    src.stop(t + 0.09);
  }
  function playTagExplosion(x, y) {
    playTone(540, 140, 0.28, "sawtooth", 0.18, { x, y, h: 0.5 });
    playTone(880, 1320, 0.18, "triangle", 0.16, { x, y, h: 0.5 });
  }
  $("soundBtn").addEventListener("click", (e) => {
    e.stopPropagation();
    soundEnabled = !soundEnabled;
    initAudio();
    if (masterGain && audioCtx) masterGain.gain.setValueAtTime(soundEnabled ? 0.55 : 0, audioCtx.currentTime);
    updateSoundBtn();
  });

  // ---------- three.js scene & WebGL shaders ----------
  const renderer = new THREE.WebGLRenderer({ antialias: true });
  renderer.setPixelRatio(Math.min(devicePixelRatio, 2));
  document.body.prepend(renderer.domElement);
  const scene = new THREE.Scene();
  scene.background = new THREE.Color(0x14111f);
  const camera = new THREE.PerspectiveCamera(75, 1, 0.05, 100);

  // Off-screen render target + fullscreen post-processing shader pass
  const renderTarget = new THREE.WebGLRenderTarget(1, 1, { minFilter: THREE.LinearFilter, magFilter: THREE.LinearFilter });
  const postScene = new THREE.Scene();
  const postCam = new THREE.OrthographicCamera(-1, 1, 1, -1, 0, 1);
  const postUniforms = {
    tDiffuse: { value: renderTarget.texture },
    uTexel: { value: new THREE.Vector2(1 / 800, 1 / 600) },
    uTime: { value: 0 },
    uLocked: { value: 0 },
    uDead: { value: 0 },
    uTagPulse: { value: 0 },
  };
  const postMat = new THREE.ShaderMaterial({
    uniforms: postUniforms,
    depthTest: false,
    depthWrite: false,
    vertexShader: `
      varying vec2 vUv;
      void main() {
        vUv = uv;
        gl_Position = vec4(position.xy, 0.0, 1.0);
      }
    `,
    fragmentShader: `
      uniform sampler2D tDiffuse;
      uniform vec2 uTexel;
      uniform float uTime;
      uniform float uLocked;
      uniform float uDead;
      uniform float uTagPulse;
      varying vec2 vUv;

      void main() {
        vec2 uv = vUv;
        // Lockout glitch wave + chromatic aberration
        float wave = sin(uv.y * 55.0 + uTime * 34.0) * 0.0045 * uLocked;
        float ca = (0.001 + 0.007 * uLocked + 0.004 * uDead) * length(uv - 0.5);
        vec2 uvr = clamp(uv + vec2(ca + wave, 0.0), 0.001, 0.999);
        vec2 uvg = clamp(uv + vec2(wave * 0.35, 0.0), 0.001, 0.999);
        vec2 uvb = clamp(uv - vec2(ca - wave, 0.0), 0.001, 0.999);

        vec3 col = vec3(
          texture2D(tDiffuse, uvr).r,
          texture2D(tDiffuse, uvg).g,
          texture2D(tDiffuse, uvb).b
        );

        // Lightweight 4-tap bloom on bright forehead codes & glowing particles
        vec3 b0 = texture2D(tDiffuse, clamp(uv + vec2(uTexel.x * 2.5, uTexel.y * 2.5), 0.0, 1.0)).rgb;
        vec3 b1 = texture2D(tDiffuse, clamp(uv + vec2(-uTexel.x * 2.5, uTexel.y * 2.5), 0.0, 1.0)).rgb;
        vec3 b2 = texture2D(tDiffuse, clamp(uv + vec2(uTexel.x * 2.5, -uTexel.y * 2.5), 0.0, 1.0)).rgb;
        vec3 b3 = texture2D(tDiffuse, clamp(uv + vec2(-uTexel.x * 2.5, -uTexel.y * 2.5), 0.0, 1.0)).rgb;
        vec3 glow = max((b0 + b1 + b2 + b3) * 0.25 - vec3(0.62), vec3(0.0));
        col += glow * 0.55;

        // Subtle scanlines + radial vignette
        float dist = length(uv - 0.5);
        float vig = smoothstep(0.95, 0.28, dist);
        col *= mix(0.68, 1.04, vig);

        // Status screen tints: red pulse on lockout/death, warm gold flash on tag
        if (uDead > 0.01) {
          float luma = dot(col, vec3(0.299, 0.587, 0.114));
          col = mix(col, vec3(luma * 1.1, luma * 0.32, luma * 0.36), uDead * 0.72);
        }
        col += vec3(1.0, 0.22, 0.28) * (uLocked * 0.18 * smoothstep(0.25, 0.75, dist));
        col += vec3(1.0, 0.72, 0.32) * (uTagPulse * 0.22);

        gl_FragColor = vec4(col, 1.0);
      }
    `,
  });
  postScene.add(new THREE.Mesh(new THREE.PlaneGeometry(2, 2), postMat));

  // Shared uniforms driving all custom world shaders
  const worldUniforms = {
    uPlayerPos: { value: new THREE.Vector3(1.5, EYE, 1.5) },
    uPlayerDir: { value: new THREE.Vector2(1, 0) },
    uReadRange: { value: readRange },
    uReadAimCos: { value: READ_AIM_COS },
    uTime: { value: 0 },
    uFogColor: { value: new THREE.Color(0x14111f) },
    uFogNear: { value: 4.5 },
    uFogFar: { value: 20.0 },
  };

  function makeSurfaceShader(mode, baseColorHex) {
    return new THREE.ShaderMaterial({
      uniforms: {
        uPlayerPos: worldUniforms.uPlayerPos,
        uPlayerDir: worldUniforms.uPlayerDir,
        uReadRange: worldUniforms.uReadRange,
        uReadAimCos: worldUniforms.uReadAimCos,
        uTime: worldUniforms.uTime,
        uFogColor: worldUniforms.uFogColor,
        uFogNear: worldUniforms.uFogNear,
        uFogFar: worldUniforms.uFogFar,
        uBaseColor: { value: new THREE.Color(baseColorHex) },
        uMode: { value: mode }, // 0 = floor, 1 = wall, 2 = ceiling
      },
      vertexShader: `
        varying vec3 vWorldPos;
        varying vec3 vWorldNormal;
        void main() {
          vec4 wp = modelMatrix * vec4(position, 1.0);
          vWorldPos = wp.xyz;
          vWorldNormal = normalize(mat3(modelMatrix) * normal);
          gl_Position = projectionMatrix * viewMatrix * wp;
        }
      `,
      fragmentShader: `
        uniform vec3 uPlayerPos;
        uniform vec2 uPlayerDir;
        uniform float uReadRange;
        uniform float uReadAimCos;
        uniform float uTime;
        uniform vec3 uFogColor;
        uniform float uFogNear;
        uniform float uFogFar;
        uniform vec3 uBaseColor;
        uniform float uMode;
        varying vec3 vWorldPos;
        varying vec3 vWorldNormal;

        void main() {
          vec3 N = normalize(vWorldNormal);
          vec3 col = uBaseColor;
          float spec = 0.0;

          if (uMode < 0.5) {
            // Procedural tile grid + bevel specular
            vec2 g = fract(vWorldPos.xz);
            float checker = mod(floor(vWorldPos.x * 2.0) + floor(vWorldPos.z * 2.0), 2.0);
            float line = step(g.x, 0.035) + step(g.y, 0.035);
            col *= mix(0.88, 1.08, checker);
            col = mix(col, vec3(0.11, 0.09, 0.19), clamp(line, 0.0, 1.0) * 0.55);
          } else if (uMode < 1.5) {
            // Procedural 3D brick pattern with simulated mortar & bevel normals
            float u = abs(N.x) > 0.5 ? vWorldPos.z : vWorldPos.x;
            float v = vWorldPos.y * 2.4;
            float row = floor(v);
            float bx = fract(u * 1.5 + mod(row, 2.0) * 0.5);
            float by = fract(v);
            float mortar = step(bx, 0.06) + step(by, 0.09);
            float bevel = smoothstep(0.06, 0.16, bx) * smoothstep(0.09, 0.18, by);
            float shade = 0.86 + 0.14 * fract(sin(dot(vec2(floor(u * 1.5), row), vec2(12.9898, 78.233))) * 43758.5453);
            col = mix(col * shade * (0.85 + 0.25 * bevel), vec3(0.10, 0.08, 0.17), clamp(mortar, 0.0, 1.0));
          } else {
            // Subtle ceiling grid
            vec2 g = fract(vWorldPos.xz);
            float grid = max(step(g.x, 0.03), step(g.y, 0.03));
            col = mix(col, vec3(0.22, 0.18, 0.35), grid * 0.35);
          }

          // Directional + ambient lighting
          vec3 sunDir = normalize(vec3(0.45, 0.85, 0.30));
          float diff = max(dot(N, sunDir), 0.0) * 0.42 + 0.45;

          // Dynamic player flashlight + ReadRange duel cone
          vec3 toFrag = vWorldPos - uPlayerPos;
          float d3 = length(toFrag);
          vec2 toXZ = vWorldPos.xz - uPlayerPos.xz;
          float d2 = length(toXZ);
          vec2 dirXZ = d2 > 0.001 ? toXZ / d2 : uPlayerDir;
          float aim = dot(dirXZ, normalize(uPlayerDir));

          float cone = smoothstep(uReadAimCos - 0.14, uReadAimCos + 0.04, aim);
          float rangeFalloff = 1.0 - smoothstep(1.0, uReadRange + 1.8, d2);
          float closeGlow = exp(-d3 * 0.38) * 0.35;
          vec3 V = normalize(uPlayerPos - vWorldPos + vec3(0.0001));
          vec3 H = normalize(V + normalize(uPlayerPos - vWorldPos + vec3(0.0001, 0.2, 0.0)));
          spec = pow(max(dot(N, H), 0.0), 24.0) * cone * rangeFalloff * 0.35;

          vec3 lit = col * (diff + closeGlow) + col * vec3(1.15, 0.92, 0.72) * (cone * rangeFalloff * 0.72) + vec3(1.0, 0.82, 0.58) * spec;

          // Floor ReadRange boundary ring inside aim cone
          if (uMode < 0.5) {
            float ring = exp(-pow((d2 - uReadRange) * 7.5, 2.0)) * smoothstep(uReadAimCos - 0.08, uReadAimCos + 0.02, aim);
            float pulse = 0.75 + 0.25 * sin(uTime * 5.0);
            lit += vec3(1.0, 0.62, 0.26) * ring * 0.55 * pulse;
          }

          // Atmospheric distance fog matching scene background
          float fog = smoothstep(uFogNear, uFogFar, d3);
          lit = mix(lit, uFogColor, fog);
          gl_FragColor = vec4(lit, 1.0);
        }
      `,
    });
  }

  // GPU particle system for tag bursts
  const MAX_PARTICLES = 256;
  const pPos = new Float32Array(MAX_PARTICLES * 3);
  const pVel = new Float32Array(MAX_PARTICLES * 3);
  const pCol = new Float32Array(MAX_PARTICLES * 3);
  const pBorn = new Float32Array(MAX_PARTICLES);
  const pLife = new Float32Array(MAX_PARTICLES);
  pBorn.fill(-999);
  pLife.fill(1);
  let pCursor = 0;

  const partGeo = new THREE.BufferGeometry();
  partGeo.setAttribute("position", new THREE.BufferAttribute(pPos, 3));
  partGeo.setAttribute("aVel", new THREE.BufferAttribute(pVel, 3));
  partGeo.setAttribute("aCol", new THREE.BufferAttribute(pCol, 3));
  partGeo.setAttribute("aBorn", new THREE.BufferAttribute(pBorn, 1));
  partGeo.setAttribute("aLife", new THREE.BufferAttribute(pLife, 1));

  const partMat = new THREE.ShaderMaterial({
    uniforms: { uTime: worldUniforms.uTime },
    transparent: true,
    depthWrite: false,
    blending: THREE.AdditiveBlending,
    vertexShader: `
      attribute vec3 aVel;
      attribute vec3 aCol;
      attribute float aBorn;
      attribute float aLife;
      uniform float uTime;
      varying vec3 vCol;
      varying float vAlpha;
      void main() {
        float age = uTime - aBorn;
        if (age < 0.0 || age > aLife) {
          vAlpha = 0.0;
          gl_Position = vec4(2.0, 2.0, 2.0, 1.0);
          gl_PointSize = 0.0;
          return;
        }
        float t = age / aLife;
        vAlpha = 1.0 - t * t;
        vCol = aCol;
        vec3 wp = position + aVel * age + vec3(0.0, -3.2 * age * age, 0.0);
        if (wp.y < 0.03) wp.y = 0.03;
        vec4 mv = modelViewMatrix * vec4(wp, 1.0);
        gl_Position = projectionMatrix * mv;
        gl_PointSize = clamp((130.0 / max(0.3, -mv.z)) * (1.0 - t * 0.5), 2.0, 34.0);
      }
    `,
    fragmentShader: `
      varying vec3 vCol;
      varying float vAlpha;
      void main() {
        if (vAlpha <= 0.001) discard;
        float d = length(gl_PointCoord - 0.5) * 2.0;
        float soft = smoothstep(1.0, 0.05, d);
        gl_FragColor = vec4(vCol * (1.2 + 0.6 * soft), soft * vAlpha);
      }
    `,
  });
  const particlePoints = new THREE.Points(partGeo, partMat);
  particlePoints.frustumCulled = false;
  scene.add(particlePoints);

  function spawnBurst(x, y, hex) {
    const t = performance.now() / 1000;
    const c = new THREE.Color(hex || 0xff9f43);
    for (let i = 0; i < 36; i++) {
      const idx = pCursor;
      pCursor = (pCursor + 1) % MAX_PARTICLES;
      const a = Math.random() * Math.PI * 2;
      const spd = 0.9 + Math.random() * 2.6;
      pPos[idx * 3] = x;
      pPos[idx * 3 + 1] = 0.42 + Math.random() * 0.25;
      pPos[idx * 3 + 2] = y;
      pVel[idx * 3] = Math.cos(a) * spd;
      pVel[idx * 3 + 1] = 1.2 + Math.random() * 2.3;
      pVel[idx * 3 + 2] = Math.sin(a) * spd;
      pCol[idx * 3] = Math.min(1, c.r + Math.random() * 0.25);
      pCol[idx * 3 + 1] = Math.min(1, c.g + Math.random() * 0.25);
      pCol[idx * 3 + 2] = Math.min(1, c.b + Math.random() * 0.2);
      pBorn[idx] = t;
      pLife[idx] = 0.55 + Math.random() * 0.45;
    }
    partGeo.attributes.position.needsUpdate = true;
    partGeo.attributes.aVel.needsUpdate = true;
    partGeo.attributes.aCol.needsUpdate = true;
    partGeo.attributes.aBorn.needsUpdate = true;
    partGeo.attributes.aLife.needsUpdate = true;
  }

  // Keep the SIDEWAYS view at 90 degrees on any screen shape.
  const H_FOV = 90;
  function resize() {
    const dpr = Math.min(devicePixelRatio, 2);
    renderer.setSize(innerWidth, innerHeight);
    renderTarget.setSize(Math.max(1, Math.floor(innerWidth * dpr)), Math.max(1, Math.floor(innerHeight * dpr)));
    postUniforms.uTexel.value.set(1 / Math.max(1, innerWidth * dpr), 1 / Math.max(1, innerHeight * dpr));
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
    const floor = new THREE.Mesh(new THREE.PlaneGeometry(W, H), makeSurfaceShader(0, 0x332b4f));
    floor.rotation.x = -Math.PI / 2; floor.position.set(W / 2, 0, H / 2); scene.add(floor);
    const ceil = new THREE.Mesh(new THREE.PlaneGeometry(W, H), makeSurfaceShader(2, 0x1b1630));
    ceil.rotation.x = Math.PI / 2; ceil.position.set(W / 2, 1.3, H / 2); scene.add(ceil);
    const box = new THREE.BoxGeometry(1, 1.3, 1);
    const wallMats = [0x6c5ba7, 0x7d69bd, 0x5f4f99].map(c => makeSurfaceShader(1, c));
    rows.forEach((row, r) => [...row].forEach((ch, c) => {
      if (ch !== "#") return;
      const m = new THREE.Mesh(box, wallMats[(r * 7 + c * 3) % 3]); m.position.set(c + 0.5, 0.65, r + 0.5); scene.add(m);
    }));
  }

  // ---------- players ----------
  const others = new Map(); // id -> { group, bodyMat, codeSprite, pupils, code, x, y, yaw, tx, ty, tyaw, seen, stepDist, readableMix }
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
  function makeBlobMaterial(color) {
    return new THREE.ShaderMaterial({
      uniforms: {
        uColor: { value: color },
        uReadable: { value: 0 },
        uTime: worldUniforms.uTime,
        uFogColor: worldUniforms.uFogColor,
        uFogNear: worldUniforms.uFogNear,
        uFogFar: worldUniforms.uFogFar,
      },
      vertexShader: `
        varying vec3 vNormalView;
        varying vec3 vViewPos;
        varying vec3 vWorldNormal;
        void main() {
          vec4 mv = modelViewMatrix * vec4(position, 1.0);
          vViewPos = -mv.xyz;
          vNormalView = normalize(normalMatrix * normal);
          vWorldNormal = normalize(mat3(modelMatrix) * normal);
          gl_Position = projectionMatrix * mv;
        }
      `,
      fragmentShader: `
        uniform vec3 uColor;
        uniform float uReadable;
        uniform float uTime;
        uniform vec3 uFogColor;
        uniform float uFogNear;
        uniform float uFogFar;
        varying vec3 vNormalView;
        varying vec3 vViewPos;
        varying vec3 vWorldNormal;
        void main() {
          vec3 N = normalize(vNormalView);
          vec3 V = normalize(vViewPos);
          float ndl = max(dot(normalize(vWorldNormal), normalize(vec3(0.45, 0.85, 0.30))), 0.0);
          vec3 base = uColor * (0.48 + 0.55 * ndl);
          float fresnel = pow(1.0 - max(dot(N, V), 0.0), 2.4);
          float pulse = 0.75 + 0.25 * sin(uTime * 8.0);
          vec3 rim = mix(vec3(0.35, 0.3, 0.65) * 0.4, vec3(1.0, 0.62, 0.26) * 1.35 * pulse, uReadable);
          vec3 col = base + rim * fresnel;
          float fog = smoothstep(uFogNear, uFogFar, length(vViewPos));
          col = mix(col, uFogColor, fog);
          gl_FragColor = vec4(col, 1.0);
        }
      `,
    });
  }
  function makeBlob(p) {
    const g = new THREE.Group();
    const color = new THREE.Color().setHSL(((p.id * 67) % 360) / 360, 0.7, 0.62);
    const bodyMat = makeBlobMaterial(color);
    const body = new THREE.Mesh(new THREE.SphereGeometry(0.3, 24, 16), bodyMat);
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
    return { group: g, bodyMat, color, name: p.name, codeSprite: code, pupils, code: "", x: p.x, y: p.y, yaw: p.yaw, tx: p.x, ty: p.y, tyaw: p.yaw, seen: 0, stepDist: 0, readableMix: 0 };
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
        if (m.readRange) { readRange = m.readRange; worldUniforms.uReadRange.value = readRange; }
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
          playTone(210, 75, 0.35, "sawtooth", 0.25, null);
        }
      }
      $("death").hidden = !dead;
      camTarget.x = m.you.x; camTarget.y = m.you.y;
      if (m.you.spawns !== lastSpawns) { // (re)spawned: jump there and face the way the server chose
        if (lastSpawns >= 0) playTone(440, 660, 0.16, "triangle", 0.15, null);
        lastSpawns = m.you.spawns; yaw = m.you.yaw; camPos.x = m.you.x; camPos.y = m.you.y;
      }
      if (m.you.score > prevScore) {
        tagPulse = 1.0;
        playTone(660, 990, 0.18, "triangle", 0.22, null);
      }
      prevScore = m.you.score;
      $("mycode").textContent = m.you.code || "---"; $("score").textContent = m.you.score;
      lockedMs = m.you.lockedMs;
      const isLocked = lockedMs > 0;
      if (isLocked && !prevLocked) playTone(150, 95, 0.22, "square", 0.18, null);
      prevLocked = isLocked;

      for (const p of m.players) {
        let o = others.get(p.id);
        if (!o) { o = makeBlob(p); others.set(p.id, o); }
        o.tx = p.x; o.ty = p.y; o.tyaw = p.yaw; o.seen = now;
        if ((p.code || "") !== o.code) {
          const hadCode = !!o.code;
          o.code = p.code || "";
          o.codeSprite.visible = !!p.code;
          if (p.code) {
            o.codeSprite.material.map = codeTexture(p.code);
            o.codeSprite.material.needsUpdate = true;
            if (!hadCode) playTone(780, 1040, 0.08, "sine", 0.1, { x: p.x, y: p.y, h: 0.7 });
          }
        }
      }
      for (const ev of m.events || []) {
        feed(ev);
        if (ev.includes(" tagged ")) {
          for (const [, o] of others) {
            if (ev.endsWith(" tagged " + o.name)) {
              spawnBurst(o.x, o.y, o.color);
              playTagExplosion(o.x, o.y);
            }
          }
        }
      }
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
    initAudio();
    playTone(520 + Number(d) * 35, 520 + Number(d) * 35, 0.045, "sine", 0.09, null);
    typed += d;
    if (typed.length >= digits) { sendGuess(typed); typed = ""; }
  }
  addEventListener("keydown", (e) => {
    if (!$("start").hidden) return;
    initAudio();
    const k = e.key.toLowerCase();
    if (k === "m") { $("soundBtn").click(); return; }
    if (/^[0-9]$/.test(e.key)) { typeDigit(e.key); e.preventDefault(); return; }
    if (e.key === "Backspace") { typed = typed.slice(0, -1); e.preventDefault(); return; }
    if (e.key === "`") { $("debug").hidden = !$("debug").hidden; return; }
    keys[k] = true;
  });
  addEventListener("keyup", (e) => { keys[e.key.toLowerCase()] = false; });
  renderer.domElement.addEventListener("click", () => { initAudio(); if (renderer.domElement.requestPointerLock) renderer.domElement.requestPointerLock(); });
  addEventListener("mousemove", (e) => { if (!dead && document.pointerLockElement === renderer.domElement) yaw += e.movementX * MOUSE; });

  // phones: left half drag = move, right half drag = turn, plus a number pad
  const touchMove = { f: false, b: false, l: false, r: false };
  const touches = new Map();
  renderer.domElement.addEventListener("touchstart", (e) => { initAudio(); for (const t of e.changedTouches) touches.set(t.identifier, { x: t.clientX, y: t.clientY, left: t.clientX < innerWidth / 2 }); }, { passive: true });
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
  function start() { initAudio(); $("start").hidden = true; connect(); }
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
    tagPulse = Math.max(0, tagPulse - dt * 3.0);

    // smooth toward the server's positions (the server is the truth)
    const k = 1 - Math.exp(-dt * 14);
    camPos.x += (camTarget.x - camPos.x) * k; camPos.y += (camTarget.y - camPos.y) * k;
    camera.position.set(camPos.x, EYE, camPos.y);
    camera.lookAt(camPos.x + Math.cos(yaw), EYE, camPos.y + Math.sin(yaw));
    updateAudioListener();

    // Update shader uniforms
    const tSec = now / 1000;
    worldUniforms.uTime.value = tSec;
    worldUniforms.uPlayerPos.value.set(camPos.x, EYE, camPos.y);
    worldUniforms.uPlayerDir.value.set(Math.cos(yaw), Math.sin(yaw));
    postUniforms.uTime.value = tSec;
    postUniforms.uLocked.value = lockedMs > 0 ? Math.min(1, lockedMs / 400) : 0;
    postUniforms.uDead.value = dead ? 1 : 0;
    postUniforms.uTagPulse.value = tagPulse;

    for (const [id, o] of others) {
      const visible = now - o.seen < 150; // the server stopped sending them: we can't see them any more
      o.group.visible = visible;
      if (now - o.seen > 3000) { scene.remove(o.group); others.delete(id); continue; }
      const oldX = o.x, oldY = o.y;
      o.x += (o.tx - o.x) * k; o.y += (o.ty - o.y) * k;
      if (visible) {
        o.stepDist += Math.hypot(o.x - oldX, o.y - oldY);
        if (o.stepDist > 0.65) { o.stepDist = 0; playFootstep(o.x, o.y); }
      }
      o.readableMix += ((o.code ? 1 : 0) - o.readableMix) * k;
      o.bodyMat.uniforms.uReadable.value = o.readableMix;

      const dy = Math.atan2(Math.sin(o.tyaw - o.yaw), Math.cos(o.tyaw - o.yaw)); o.yaw += dy * k;
      o.group.position.set(o.x, Math.abs(Math.sin(now / 160 + id)) * 0.04, o.y);
      o.group.rotation.y = -o.yaw;
      o.pupils.forEach((p, i) => { p.position.z = (i ? 1 : -1) * 0.1 + Math.sin(now / 90 + i * 2 + id) * 0.02; p.position.y = 0.42 + Math.cos(now / 110 + i + id) * 0.02; });
    }

    drawTyped();
    if (!$("debug").hidden && now - lastDebug > 250) { lastDebug = now; try { $("debug").textContent = JSON.stringify(JSON.parse(lastMsgText), null, 1); } catch (_) {} }

    renderer.setRenderTarget(renderTarget);
    renderer.render(scene, camera);
    renderer.setRenderTarget(null);
    renderer.render(postScene, postCam);
    requestAnimationFrame(frame);
  }
  requestAnimationFrame(frame);
})();

// Register the service worker so the site can be installed as an app (see sw.js).
if ("serviceWorker" in navigator) {
  navigator.serviceWorker.register("/sw.js").catch(err => console.warn("service worker not registered:", err));
}
