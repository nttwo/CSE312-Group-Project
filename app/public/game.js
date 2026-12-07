// game.js: the 3D client. It draws what the server says and sends what you press.
// It never decides anything about the game: no hit checks, no codes it wasn't sent.

(() => {
  const $ = id => document.getElementById(id);
  const EYE = 0.55;            // camera height in tiles
  const TURN_KEYS = 2.6;       // radians per second with arrow keys
  const MOUSE = 0.0025;        // radians per pixel of mouse movement
  const READ_AIM_COS = Math.cos(25 * Math.PI / 180);

  let ws, myId = 0, digits = 4, readRange = 6.0, mapRows = [], mazeBuilt = false, inputTimer = null;
  let yaw = 0, baseFov = 75, typed = "", lockedMs = 0, codeMod = 0, modMs = 0, prevCodeMod = 0, lastMsgText = "";
  let coverMs = 0, dashMs = 0, sonarMs = 0, dashMix = 0, lastSonarBeep = 0, latestSonar = [];
  let dead = false, deathRemainingMs = 0, deathReceivedAt = 0;
  let prevScore = 0, prevLocked = false, tagPulse = 0, lavaPulse = 0, toastTimer = null, myStepDist = 0, walkPhase = 0;
  let lavaZones = [];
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
      masterGain.gain.value = soundEnabled ? 0.85 : 0;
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
    p.refDistance = 3.2;
    p.maxDistance = 26;
    p.rolloffFactor = 0.85;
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
    g.gain.exponentialRampToValueAtTime(vol, t + 0.008);
    g.gain.exponentialRampToValueAtTime(0.0001, t + dur);
    osc.connect(g);
    g.connect(pos ? makePanner(pos.x, pos.h ?? EYE, pos.y) : masterGain);
    osc.start(t);
    osc.stop(t + dur + 0.02);
  }
  function playFootstep(x, y, isSelf) {
    if (!soundEnabled || !audioCtx || audioCtx.state !== "running" || !noiseBuf) return;
    const t = audioCtx.currentTime;
    const dest = isSelf ? masterGain : makePanner(x, 0.15, y);

    // Low body thud (audible even on small laptop speakers)
    const osc = audioCtx.createOscillator();
    const og = audioCtx.createGain();
    osc.type = "triangle";
    osc.frequency.setValueAtTime(isSelf ? 105 : 135, t);
    osc.frequency.exponentialRampToValueAtTime(42, t + 0.065);
    og.gain.setValueAtTime(0.0001, t);
    og.gain.exponentialRampToValueAtTime(isSelf ? 0.14 : 0.36, t + 0.006);
    og.gain.exponentialRampToValueAtTime(0.0001, t + 0.075);
    osc.connect(og);
    og.connect(dest);
    osc.start(t);
    osc.stop(t + 0.085);

    // Crisp shoe-tap transient for directional HRTF localization
    const src = audioCtx.createBufferSource();
    src.buffer = noiseBuf;
    const filter = audioCtx.createBiquadFilter();
    filter.type = "bandpass";
    filter.frequency.setValueAtTime((isSelf ? 680 : 880) + Math.random() * 220, t);
    filter.Q.value = 1.4;
    const ng = audioCtx.createGain();
    ng.gain.setValueAtTime(0.0001, t);
    ng.gain.exponentialRampToValueAtTime(isSelf ? 0.12 : 0.34, t + 0.004);
    ng.gain.exponentialRampToValueAtTime(0.0001, t + 0.055);
    src.connect(filter);
    filter.connect(ng);
    ng.connect(dest);
    src.start(t);
    src.stop(t + 0.07);
  }
  function playTagExplosion(x, y) {
    playTone(540, 140, 0.3, "sawtooth", 0.24, { x, y, h: 0.5 });
    playTone(880, 1320, 0.2, "triangle", 0.22, { x, y, h: 0.5 });
  }
  $("soundBtn").addEventListener("click", (e) => {
    e.stopPropagation();
    soundEnabled = !soundEnabled;
    initAudio();
    if (masterGain && audioCtx) masterGain.gain.setValueAtTime(soundEnabled ? 0.85 : 0, audioCtx.currentTime);
    updateSoundBtn();
  });

  // ---------- three.js scene & WebGL shaders ----------
  const renderer = new THREE.WebGLRenderer({ antialias: true });
  renderer.setPixelRatio(Math.min(devicePixelRatio, 2));
  document.body.prepend(renderer.domElement);
  const scene = new THREE.Scene();
  scene.background = new THREE.Color(0x0c0a14);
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
    uLavaPulse: { value: 0 },
    uInLava: { value: 0 },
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
      uniform float uLavaPulse;
      uniform float uInLava;
      varying vec2 vUv;

      void main() {
        vec2 uv = vUv;
        float heat = sin(uv.y * 28.0 + uTime * 18.0) * 0.003 * max(uLavaPulse, uInLava * 0.6);
        float wave = sin(uv.y * 55.0 + uTime * 34.0) * 0.0045 * uLocked + heat;
        float ca = (0.001 + 0.007 * uLocked + 0.005 * uLavaPulse + 0.004 * uDead) * length(uv - 0.5);
        vec2 uvr = clamp(uv + vec2(ca + wave, 0.0), 0.001, 0.999);
        vec2 uvg = clamp(uv + vec2(wave * 0.35, 0.0), 0.001, 0.999);
        vec2 uvb = clamp(uv - vec2(ca - wave, 0.0), 0.001, 0.999);

        vec3 col = vec3(
          texture2D(tDiffuse, uvr).r,
          texture2D(tDiffuse, uvg).g,
          texture2D(tDiffuse, uvb).b
        );

        // 4-tap bloom on neon trims, forehead codes, and particles
        vec3 b0 = texture2D(tDiffuse, clamp(uv + vec2(uTexel.x * 2.5, uTexel.y * 2.5), 0.0, 1.0)).rgb;
        vec3 b1 = texture2D(tDiffuse, clamp(uv + vec2(-uTexel.x * 2.5, uTexel.y * 2.5), 0.0, 1.0)).rgb;
        vec3 b2 = texture2D(tDiffuse, clamp(uv + vec2(uTexel.x * 2.5, -uTexel.y * 2.5), 0.0, 1.0)).rgb;
        vec3 b3 = texture2D(tDiffuse, clamp(uv + vec2(-uTexel.x * 2.5, -uTexel.y * 2.5), 0.0, 1.0)).rgb;
        vec3 glow = max((b0 + b1 + b2 + b3) * 0.25 - vec3(0.55), vec3(0.0));
        col += glow * 0.65;

        float dist = length(uv - 0.5);
        float vig = smoothstep(0.95, 0.28, dist);
        col *= mix(0.62, 1.05, vig);

        if (uDead > 0.01) {
          float luma = dot(col, vec3(0.299, 0.587, 0.114));
          col = mix(col, vec3(luma * 1.1, luma * 0.32, luma * 0.36), uDead * 0.72);
        }
        float edgeMask = smoothstep(0.18, 0.72, dist);
        float lavaTint = max(uLavaPulse * 0.65, uInLava * (0.28 + 0.12 * sin(uTime * 10.0)));
        col = mix(col, vec3(0.95, 0.14, 0.12), clamp(lavaTint * edgeMask, 0.0, 0.75));
        col += vec3(1.0, 0.25, 0.12) * (uLavaPulse * 0.22);
        col += vec3(1.0, 0.22, 0.28) * (uLocked * 0.18 * smoothstep(0.25, 0.75, dist));
        col += vec3(1.0, 0.72, 0.32) * (uTagPulse * 0.24);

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
    uMapSize: { value: new THREE.Vector2(51, 31) },
    uLava: { value: Array.from({ length: 24 }, () => new THREE.Vector3()) },
    uLavaCount: { value: 0 },
    uFogColor: { value: new THREE.Color(0x0c0a14) },
    uFogNear: { value: 3.5 },
    uFogFar: { value: 14.5 },
  };

  function makeSurfaceShader(mode, baseColorHex) {
    return new THREE.ShaderMaterial({
      uniforms: {
        uPlayerPos: worldUniforms.uPlayerPos,
        uPlayerDir: worldUniforms.uPlayerDir,
        uReadRange: worldUniforms.uReadRange,
        uReadAimCos: worldUniforms.uReadAimCos,
        uTime: worldUniforms.uTime,
        uMapSize: worldUniforms.uMapSize,
        uLava: worldUniforms.uLava,
        uLavaCount: worldUniforms.uLavaCount,
        uFogColor: worldUniforms.uFogColor,
        uFogNear: worldUniforms.uFogNear,
        uFogFar: worldUniforms.uFogFar,
        uBaseColor: { value: new THREE.Color(baseColorHex) },
        uMode: { value: mode }, // 0 = floor, 1 = wall (instanced), 2 = ceiling
      },
      vertexShader: `
        varying vec3 vWorldPos;
        varying vec3 vWorldNormal;
        void main() {
          vec4 localPos = vec4(position, 1.0);
          vec3 localNormal = normal;
          #ifdef USE_INSTANCING
            localPos = instanceMatrix * localPos;
            localNormal = mat3(instanceMatrix) * localNormal;
          #endif
          vec4 wp = modelMatrix * localPos;
          vWorldPos = wp.xyz;
          vWorldNormal = normalize(mat3(modelMatrix) * localNormal);
          gl_Position = projectionMatrix * viewMatrix * wp;
        }
      `,
      fragmentShader: `
        uniform vec3 uPlayerPos;
        uniform vec2 uPlayerDir;
        uniform float uReadRange;
        uniform float uReadAimCos;
        uniform float uTime;
        uniform vec2 uMapSize;
        uniform vec3 uLava[24];
        uniform float uLavaCount;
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
          vec3 emissive = vec3(0.0);
          float specStrength = 0.35;

          if (uMode < 0.5) {
            // Wet-tile floor with subtle grid + warm central arena ring
            vec2 g = fract(vWorldPos.xz);
            float checker = mod(floor(vWorldPos.x * 2.0) + floor(vWorldPos.z * 2.0), 2.0);
            float line = max(step(g.x, 0.03), step(g.y, 0.03));
            col *= mix(0.84, 1.12, checker);
            col = mix(col, vec3(0.07, 0.06, 0.13), line * 0.65);
            specStrength = mix(0.55, 0.85, checker);

            float centerDist = length(vWorldPos.xz - uMapSize * 0.5);
            float arenaRing = exp(-pow((centerDist - 4.2) * 5.0, 2.0));
            emissive += vec3(1.0, 0.68, 0.25) * arenaRing * 0.25;

            // Bubbling lava hazard pools on the floor (single magma shade pass for performance)
            float maxPool = 0.0, maxRim = 0.0;
            for (int i = 0; i < 24; i++) {
              if (float(i) >= uLavaCount) break;
              vec3 lv = uLava[i];
              float ld = length(vWorldPos.xz - lv.xy);
              maxPool = max(maxPool, smoothstep(lv.z + 0.08, lv.z - 0.14, ld));
              maxRim = max(maxRim, exp(-pow((ld - lv.z) * 5.0, 2.0)));
            }
            if (maxPool > 0.005 || maxRim > 0.005) {
              float magma = 0.5 + 0.5 * sin(vWorldPos.x * 6.5 + uTime * 2.5 + sin(vWorldPos.z * 5.5 - uTime * 2.1));
              vec3 lavaCol = mix(vec3(0.32, 0.04, 0.06), vec3(1.0, 0.34, 0.12), magma * magma);
              lavaCol = mix(lavaCol, vec3(1.0, 0.78, 0.25), smoothstep(0.75, 0.98, magma));
              col = mix(col, lavaCol * 0.6, maxPool);
              emissive += lavaCol * maxPool * 1.15 + vec3(1.0, 0.28, 0.12) * maxRim * 0.45;
            }
          } else if (uMode < 1.5) {
            // Clean procedural brick walls with subtle per-brick color variation and mortar
            float u = abs(N.x) > 0.5 ? vWorldPos.z : vWorldPos.x;
            float v = vWorldPos.y * 2.4;
            float row = floor(v);
            float bx = fract(u * 1.5 + mod(row, 2.0) * 0.5);
            float by = fract(v);
            float mortar = step(bx, 0.06) + step(by, 0.09);
            float bevel = smoothstep(0.06, 0.16, bx) * smoothstep(0.09, 0.18, by);
            float shade = 0.82 + 0.18 * fract(sin(dot(vec2(floor(u * 1.5), row), vec2(12.9898, 78.233))) * 43758.5453);
            col = mix(col * shade * (0.82 + 0.28 * bevel), vec3(0.08, 0.06, 0.14), clamp(mortar, 0.0, 1.0));
          } else {
            // Subtle dark ceiling grid
            vec2 g = fract(vWorldPos.xz * 0.5);
            float beam = max(step(g.x, 0.04), step(g.y, 0.04));
            col = mix(col, vec3(0.16, 0.13, 0.27), beam * 0.45);
          }

          // Low ambient so the flashlight cone genuinely matters for spotting opponents
          vec3 sunDir = normalize(vec3(0.45, 0.85, 0.30));
          float ambient = max(dot(N, sunDir), 0.0) * 0.14 + 0.16;

          // Dynamic player flashlight + ReadRange duel cone
          vec3 toFrag = vWorldPos - uPlayerPos;
          float d3 = length(toFrag);
          vec2 toXZ = vWorldPos.xz - uPlayerPos.xz;
          float d2 = length(toXZ);
          vec2 dirXZ = d2 > 0.001 ? toXZ / d2 : uPlayerDir;
          float aim = dot(dirXZ, normalize(uPlayerDir));

          float cone = smoothstep(uReadAimCos - 0.12, uReadAimCos + 0.04, aim);
          float rangeFalloff = 1.0 - smoothstep(1.2, uReadRange + 3.2, d2);
          float closeGlow = exp(-d3 * 0.55) * 0.22;

          vec3 V = normalize(uPlayerPos - vWorldPos + vec3(0.0001));
          vec3 H = normalize(V + normalize(uPlayerPos - vWorldPos + vec3(0.0001, 0.2, 0.0)));
          float spec = pow(max(dot(N, H), 0.0), 28.0) * cone * rangeFalloff * specStrength;

          vec3 beamColor = vec3(1.15, 0.95, 0.78);
          vec3 lit = col * (ambient + closeGlow)
                   + col * beamColor * (cone * rangeFalloff * 1.15)
                   + beamColor * spec
                   + emissive;

          // Floor ReadRange boundary arc inside aim cone
          if (uMode < 0.5) {
            float ring = exp(-pow((d2 - uReadRange) * 7.5, 2.0)) * smoothstep(uReadAimCos - 0.08, uReadAimCos + 0.02, aim);
            float pulse = 0.75 + 0.25 * sin(uTime * 5.0);
            lit += vec3(1.0, 0.62, 0.26) * ring * 0.65 * pulse;
          }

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
    baseFov = Math.min(80, v);
    camera.fov = baseFov;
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
    worldUniforms.uMapSize.value.set(W, H);

    const floor = new THREE.Mesh(new THREE.PlaneGeometry(W, H), makeSurfaceShader(0, 0x332b4f));
    floor.rotation.x = -Math.PI / 2; floor.position.set(W / 2, 0, H / 2); scene.add(floor);

    const ceil = new THREE.Mesh(new THREE.PlaneGeometry(W, H), makeSurfaceShader(2, 0x151126));
    ceil.rotation.x = Math.PI / 2; ceil.position.set(W / 2, 1.3, H / 2); scene.add(ceil);

    // Count walls once and render the entire maze in a SINGLE InstancedMesh draw call (scales smoothly for 40-50 players)
    const wallCoords = [];
    rows.forEach((row, r) => [...row].forEach((ch, c) => {
      if (ch === "#") wallCoords.push([c + 0.5, 0.65, r + 0.5]);
    }));
    if (wallCoords.length > 0) {
      const box = new THREE.BoxGeometry(1, 1.3, 1);
      const wallMat = makeSurfaceShader(1, 0x6c5ba7);
      const walls = new THREE.InstancedMesh(box, wallMat, wallCoords.length);
      const dummy = new THREE.Object3D();
      wallCoords.forEach((pos, idx) => {
        dummy.position.set(pos[0], pos[1], pos[2]);
        dummy.updateMatrix();
        walls.setMatrixAt(idx, dummy.matrix);
      });
      walls.instanceMatrix.needsUpdate = true;
      scene.add(walls);
    }
  }

  // ---------- players (shared geometries & eye materials for 40-50 player performance) ----------
  const others = new Map();
  const codeTextures = new Map();
  const sharedBodyGeo = new THREE.SphereGeometry(0.3, 20, 14);
  const sharedEyeGeo = new THREE.SphereGeometry(0.075, 10, 8);
  const sharedPupilGeo = new THREE.SphereGeometry(0.035, 8, 6);
  const sharedRingGeo = new THREE.RingGeometry(0.36, 0.44, 24);
  const sharedWhiteMat = new THREE.MeshBasicMaterial({ color: 0xffffff });
  const sharedBlackMat = new THREE.MeshBasicMaterial({ color: 0x111111 });

  // Powerup crystal pickups (shared geometries, materials & sprites for 40-50 player performance)
  const PICKUP_INFO = {
    plus1:  { color: 0x6be3b0, hex: "#6be3b0", label: "+1",    toast: "+1 DIGIT (8s)",        cls: "buff",  tone: [580, 1180] },
    cover:  { color: 0x64d2ff, hex: "#64d2ff", label: "COVER", toast: "CODE COVER (3s)",      cls: "cover", tone: [420, 740] },
    reroll: { color: 0xff9f43, hex: "#ff9f43", label: "NEW",   toast: "NEW CODE!",            cls: "kill",  tone: [520, 880] },
    dash:   { color: 0xffd166, hex: "#ffd166", label: "DASH",  toast: "DASH BOOST (6s)",      cls: "dash",  tone: [620, 1320] },
    sonar:  { color: 0xc77dff, hex: "#c77dff", label: "SONAR", toast: "SONAR PING (4s)",      cls: "sonar", tone: [880, 1240] },
  };
  const pickupMeshes = new Map();
  const sharedPickupGeo = new THREE.OctahedronGeometry(0.22, 0);
  const sharedPickupRingGeo = new THREE.RingGeometry(0.26, 0.36, 24);
  const sharedPickupWireMat = new THREE.MeshBasicMaterial({ color: 0xfff6e0, wireframe: true });
  const pickupKindMats = {};
  const pickupRingMats = {};
  const pickupLabelMats = {};
  function getPickupAssets(kind) {
    const k = PICKUP_INFO[kind] ? kind : "plus1";
    const info = PICKUP_INFO[k];
    if (!pickupKindMats[k]) {
      pickupKindMats[k] = new THREE.MeshBasicMaterial({ color: info.color });
      pickupRingMats[k] = new THREE.MeshBasicMaterial({ color: info.color, side: THREE.DoubleSide, transparent: true, opacity: 0.78, depthWrite: false });
      const cv = document.createElement("canvas");
      cv.width = 160; cv.height = 64;
      const ctx = cv.getContext("2d");
      ctx.fillStyle = "rgba(20,17,31,0.78)";
      ctx.beginPath(); ctx.roundRect(8, 10, 144, 44, 14); ctx.fill();
      ctx.strokeStyle = info.hex; ctx.lineWidth = 3; ctx.stroke();
      ctx.font = "bold 28px ui-monospace, Menlo, monospace";
      ctx.textAlign = "center"; ctx.textBaseline = "middle";
      ctx.fillStyle = info.hex;
      ctx.fillText(info.label, 80, 33);
      const tex = new THREE.CanvasTexture(cv);
      tex.minFilter = THREE.LinearFilter;
      pickupLabelMats[k] = new THREE.SpriteMaterial({ map: tex, transparent: true, depthTest: true });
    }
    return { crystalMat: pickupKindMats[k], ringMat: pickupRingMats[k], labelMat: pickupLabelMats[k] };
  }

  function syncPickups(list) {
    const active = new Set();
    for (const pk of list || []) {
      active.add(pk.id);
      if (!pickupMeshes.has(pk.id)) {
        const assets = getPickupAssets(pk.kind);
        const g = new THREE.Group();
        const crystal = new THREE.Mesh(sharedPickupGeo, assets.crystalMat);
        const wire = new THREE.Mesh(sharedPickupGeo, sharedPickupWireMat);
        wire.scale.setScalar(1.06);
        crystal.add(wire);
        crystal.position.y = 0.46;
        g.add(crystal);
        const ring = new THREE.Mesh(sharedPickupRingGeo, assets.ringMat);
        ring.rotation.x = -Math.PI / 2;
        ring.position.y = 0.025;
        g.add(ring);
        const label = new THREE.Sprite(assets.labelMat);
        label.scale.set(0.75, 0.3, 1);
        label.position.y = 0.92;
        g.add(label);
        g.position.set(pk.x, 0, pk.y);
        scene.add(g);
        pickupMeshes.set(pk.id, { group: g, crystal });
      }
    }
    for (const [id, item] of pickupMeshes) {
      if (!active.has(id)) {
        scene.remove(item.group);
        pickupMeshes.delete(id);
      }
    }
  }

  function codeTexture(code) {
    if (!codeTextures.has(code)) codeTextures.set(code, canvasTexture(256, 128, (g, w, h) => {
      g.fillStyle = "#fff6e0"; g.beginPath(); g.roundRect ? g.roundRect(8, 8, w - 16, h - 16, 24) : g.rect(8, 8, w - 16, h - 16); g.fill();
      g.lineWidth = 8; g.strokeStyle = "#ff9f43"; g.stroke();
      g.fillStyle = "#1d1a2b"; g.font = (code.length >= 5 ? "bold 66px" : "bold 84px") + " Trebuchet MS, sans-serif"; g.textAlign = "center"; g.textBaseline = "middle"; g.fillText(code, w / 2, h / 2 + 4);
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
    const body = new THREE.Mesh(sharedBodyGeo, bodyMat);
    body.scale.set(1, 1.15, 1); body.position.y = 0.34; g.add(body);
    const pupils = [];
    for (const side of [-1, 1]) {   // googly eyes on the front (+x in the group's own space)
      const eye = new THREE.Mesh(sharedEyeGeo, sharedWhiteMat); eye.position.set(0.26, 0.42, side * 0.1); g.add(eye);
      const pupil = new THREE.Mesh(sharedPupilGeo, sharedBlackMat); pupil.position.set(0.33, 0.42, side * 0.1); g.add(pupil); pupils.push(pupil);
    }
    const ringMat = new THREE.MeshBasicMaterial({ color: 0xff9f43, side: THREE.DoubleSide, transparent: true, opacity: 0.85, depthWrite: false });
    const ring = new THREE.Mesh(sharedRingGeo, ringMat);
    ring.rotation.x = -Math.PI / 2;
    ring.position.y = 0.02;
    ring.visible = false;
    g.add(ring);

    const code = new THREE.Sprite(new THREE.SpriteMaterial({ map: codeTexture("0000"), depthTest: true }));
    code.scale.set(0.46, 0.23, 1); code.position.set(0.22, 0.72, 0); code.visible = false; g.add(code);
    const label = nameSprite(p.name); label.position.y = 1.0; g.add(label);
    scene.add(g);
    return { group: g, bodyMat, ring, color, name: p.name, codeSprite: code, pupils, code: "", x: p.x, y: p.y, yaw: p.yaw, tx: p.x, ty: p.y, tyaw: p.yaw, seen: 0, stepDist: 0, readableMix: 0 };
  }

  // ---------- network ----------
  function connect() {
    const proto = location.protocol === "https:" ? "wss" : "ws";
    let welcomed = false;
    ws = new WebSocket(proto + "://" + location.host + "/ws");
    const sock = ws; // this connection; once ws points elsewhere, its events are ignored
    ws.onmessage = (e) => {
      if (sock !== ws) return; // an old connection we already left
      const m = JSON.parse(e.data);
      if (m.t === "welcome") {
        welcomed = true;
        myId = m.id; digits = m.digits; mapRows = m.map;
        pred.ready = false; // a new connection: take the first server position as is
        if (m.readRange) { readRange = m.readRange; worldUniforms.uReadRange.value = readRange; }
        const lava = m.lava || [];
        lavaZones = lava;
        worldUniforms.uLavaCount.value = Math.min(24, lava.length);
        for (let i = 0; i < 24; i++) {
          const lv = lava[i];
          worldUniforms.uLava.value[i].set(lv ? lv.x : 0, lv ? lv.y : 0, lv ? lv.r : 0);
        }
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
          playTone(210, 75, 0.35, "sawtooth", 0.3, null);
        }
      }
      $("death").hidden = !dead;
      camTarget.x = m.you.x; camTarget.y = m.you.y;
      if (m.you.spawns !== lastSpawns) { // (re)spawned: jump there and face the way the server chose
        if (lastSpawns >= 0) playTone(440, 660, 0.16, "triangle", 0.18, null);
        lastSpawns = m.you.spawns; yaw = m.you.yaw; camPos.x = m.you.x; camPos.y = m.you.y;
        snapPrediction(m.you.x, m.you.y);
      } else if (!pred.ready || dead) {
        snapPrediction(m.you.x, m.you.y); // first update, or dead: the server's position is exact
      } else {
        reconcile(m.you.x, m.you.y);
      }
      codeMod = m.you.codeMod || 0;
      modMs = m.you.modMs || 0;
      coverMs = m.you.coverMs || 0;
      dashMs = m.you.dashMs || 0;
      sonarMs = m.you.sonarMs || 0;
      latestSonar = m.sonar || [];
      if (m.you.picked && !dead) {
        const info = PICKUP_INFO[m.you.picked] || PICKUP_INFO.plus1;
        playTone(info.tone[0], info.tone[1], 0.18, "triangle", 0.24, null);
        spawnBurst(camPos.x, camPos.y, info.color);
        showToast(info.toast, info.cls);
      } else if (codeMod < prevCodeMod && modMs > 0 && !dead) {
        lavaPulse = 1.0;
        playTone(190, 85, 0.28, "sawtooth", 0.28, null);
        spawnBurst(camPos.x, camPos.y, 0xff4d2e);
        showToast("-1 DIGIT! (LAVA)", "debuff");
      }
      prevCodeMod = codeMod;
      if (m.you.score > prevScore) {
        tagPulse = 1.0;
        playTone(660, 990, 0.18, "triangle", 0.25, null);
        const meName = $("hudUser").textContent || "";
        let victim = "";
        if (meName) {
          for (const ev of m.events || []) {
            if (ev.startsWith(meName + " tagged ")) victim = ev.slice(meName.length + 8);
          }
        }
        showToast(victim ? "TAGGED " + victim + "! +1" : "TAGGED! +1", "kill");
      }
      prevScore = m.you.score;
      $("mycode").textContent = m.you.code || "---"; $("score").textContent = m.you.score;
      lockedMs = m.you.lockedMs;
      const isLocked = lockedMs > 0;
      if (isLocked && !prevLocked) playTone(150, 95, 0.22, "square", 0.22, null);
      prevLocked = isLocked;
      syncPickups(m.pickups);

      for (const p of m.players) {
        let o = others.get(p.id);
        if (!o) { o = makeBlob(p); others.set(p.id, o); }
        o.tx = p.x; o.ty = p.y; o.tyaw = p.yaw; o.seen = now;
        if ((p.code || "") !== o.code) {
          const hadCode = !!o.code;
          o.code = p.code || "";
          o.codeSprite.visible = !!p.code;
          o.ring.visible = !!p.code;
          if (p.code) {
            o.codeSprite.material.map = codeTexture(p.code);
            o.codeSprite.material.needsUpdate = true;
            if (!hadCode) playTone(780, 1040, 0.08, "sine", 0.16, { x: p.x, y: p.y, h: 0.7 });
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
    ws.onclose = (ev) => {
      if (sock !== ws) return; // we left this connection on purpose (or a newer one replaced it): stay quiet
      clearInterval(inputTimer);
      if (!welcomed) {
        $("start").hidden = false;
        checkSession().then(() => setAuthMsg("Session expired or unauthorized. Please log in.", false));
        return;
      }
      if (ev.code === 4001) { // the server replaced this connection with a newer one of the same user
        feed("You joined from another tab or device.");
        return;
      }
      if (ev.code === 1008) { // the login (JWT) expired
        leaveGame();
        checkSession().then(() => setAuthMsg("Your login expired. Log in again to play.", false));
        return;
      }
      feed("Disconnected from the server. Reload to rejoin.");
    };
    clearInterval(inputTimer);
    inputTimer = setInterval(sendInput, 50);
  }
  let lastSpawns = -1;
  // Which movement keys are held, e.g. "1000" = forward only.
  function moveBits() {
    const f = !dead && !!(keys.w || keys.arrowup || touchMove.f), b = !dead && !!(keys.s || keys.arrowdown || touchMove.b);
    const l = !dead && !!(keys.a || touchMove.l), r = !dead && !!(keys.d || touchMove.r);
    return (f ? "1" : "0") + (b ? "1" : "0") + (l ? "1" : "0") + (r ? "1" : "0");
  }
  let lastMoveSent = "0000", lastEarlySend = 0;
  function sendInput() {
    if (!ws || ws.readyState !== 1) return;
    const m = moveBits();
    lastMoveSent = m;
    ws.send(JSON.stringify({ t: "input", f: m[0] === "1", b: m[1] === "1", l: m[2] === "1", r: m[3] === "1", yaw }));
  }
  // Called every frame: when a movement key changes, send right away instead of waiting up to
  // 50 ms for the timer. At most 10 early sends a second, so with the timer's 20 we stay at 30/s,
  // under the server's limit of 40 (guesses share that limit, so they are never dropped).
  function sendInputIfMoveChanged(now) {
    if (now - lastEarlySend < 100 || moveBits() === lastMoveSent) return;
    lastEarlySend = now;
    sendInput();
  }

  // ---------- Client-side prediction (your own movement only) ----------
  // The server owns your position, but waiting a network round trip (100-300 ms on campus Wi-Fi)
  // to see yourself move feels laggy. So we move you on screen right away with the SAME rules as
  // the server (game.go move/blocked: 3 tiles/s, x1.6 while dashing, slide along walls), and keep
  // nudging that prediction toward what the server says. The server still decides everything.
  const MOVE_SPEED = 3.0, DASH_MULT = 1.6, RADIUS = 0.3, HISTORY_MS = 700, SNAP_DIST = 1.5;
  const pred = { x: 1.5, y: 1.5, ready: false };
  const predHistory = []; // where we predicted we were over the last HISTORY_MS: {t, x, y}
  function wallAt(x, y) {
    const r = Math.floor(y), c = Math.floor(x);
    return r < 0 || r >= mapRows.length || c < 0 || c >= mapRows[0].length || mapRows[r][c] === "#";
  }
  function blockedAt(x, y) {
    return wallAt(x - RADIUS, y - RADIUS) || wallAt(x + RADIUS, y - RADIUS) || wallAt(x - RADIUS, y + RADIUS) || wallAt(x + RADIUS, y + RADIUS);
  }
  function predictMove(dt) {
    const m = moveBits(); // "fblr", already "0000" while dead
    if (m === "0000" || !mapRows.length) return;
    const fx = Math.cos(yaw), fy = Math.sin(yaw), rx = -fy, ry = fx;
    let dx = 0, dy = 0;
    if (m[0] === "1") { dx += fx; dy += fy; }
    if (m[1] === "1") { dx -= fx; dy -= fy; }
    if (m[3] === "1") { dx += rx; dy += ry; }
    if (m[2] === "1") { dx -= rx; dy -= ry; }
    const l = Math.hypot(dx, dy);
    if (l === 0) return;
    const step = MOVE_SPEED * (dashMs > 0 ? DASH_MULT : 1) * dt / l;
    const nx = pred.x + dx * step, ny = pred.y + dy * step;
    if (!blockedAt(nx, pred.y)) pred.x = nx; // one axis at a time, like the server, to slide along walls
    if (!blockedAt(pred.x, ny)) pred.y = ny;
  }
  function snapPrediction(x, y) { pred.x = x; pred.y = y; pred.ready = true; predHistory.length = 0; }
  // The server's position is where we were about one round trip ago, so compare it with the
  // closest point on our recent predicted path (not with where we are now). The gap is the
  // prediction's error: fix 15% of it per server update (30 a second), so it never jumps.
  function reconcile(sx, sy) {
    let best = null, bestD = Infinity;
    for (const h of predHistory) {
      const d = (h.x - sx) * (h.x - sx) + (h.y - sy) * (h.y - sy);
      if (d < bestD) { bestD = d; best = h; }
    }
    if (!best) best = { x: pred.x, y: pred.y };
    if (Math.sqrt(Math.min(bestD, (pred.x - sx) ** 2 + (pred.y - sy) ** 2)) > SNAP_DIST) { snapPrediction(sx, sy); return; }
    const cx = (sx - best.x) * 0.15, cy = (sy - best.y) * 0.15;
    if (blockedAt(pred.x + cx, pred.y + cy)) return; // never nudge into a wall; the next update will try again
    pred.x += cx; pred.y += cy;
    for (const h of predHistory) { h.x += cx; h.y += cy; } // the path moved too, so we don't correct twice
  }
  function sendGuess(code) { if (ws && ws.readyState === 1) ws.send(JSON.stringify({ t: "guess", code })); }

  // ---------- HUD ----------
  function showToast(text, kind) {
    const el = $("toast");
    el.textContent = text;
    el.className = "hud " + kind;
    el.hidden = false;
    clearTimeout(toastTimer);
    toastTimer = setTimeout(() => { el.hidden = true; }, 1800);
  }
  function feed(text) {
    const d = document.createElement("div"); d.textContent = text; $("feed").prepend(d);
    setTimeout(() => d.remove(), 6000);
    while ($("feed").children.length > 6) $("feed").lastChild.remove();
  }
  function drawBoard(rows) {
    rows.sort((a, b) => b.score - a.score || a.tagged - b.tagged);
    const t = document.createElement("table");
    const hr = t.createTHead().insertRow();
    const hp = document.createElement("th"); hp.textContent = "Player"; hr.appendChild(hp);
    const hk = document.createElement("th"); hk.textContent = "Kills"; hk.className = "n"; hr.appendChild(hk);
    const hd = document.createElement("th"); hd.textContent = "Deaths"; hd.className = "n"; hr.appendChild(hd);
    const tb = t.createTBody();
    for (const r of rows) {
      const tr = tb.insertRow();
      if (!r.bot && r.name === $("hudUser").textContent) tr.className = "me"; // your own row
      tr.insertCell().textContent = (r.bot ? "🤖 " : "") + r.name;
      const s = tr.insertCell(); s.textContent = r.score; s.className = "n";
      const g = tr.insertCell(); g.textContent = r.tagged; g.className = "n";
    }
    $("board").replaceChildren(t);
  }
  function aimedTargetLength() {
    let best = null, bestAng = Infinity;
    const now = performance.now();
    for (const [, o] of others) {
      if (now - o.seen >= 150 || !o.code) continue;
      const a = Math.atan2(o.y - camPos.y, o.x - camPos.x);
      const diff = Math.abs(Math.atan2(Math.sin(a - yaw), Math.cos(a - yaw)));
      if (diff < bestAng) { bestAng = diff; best = o; }
    }
    return best ? best.code.length : digits;
  }
  function drawTyped() {
    const el = $("typed");
    const wantLen = Math.max(typed.length, aimedTargetLength());
    el.textContent = (typed + "_".repeat(wantLen)).slice(0, wantLen);
    el.classList.toggle("locked", lockedMs > 0);
  }
  function drawModBadge() {
    const b = $("modBadge");
    if (!codeMod || modMs <= 0 || dead) { b.hidden = true; }
    else {
      b.hidden = false;
      b.className = codeMod > 0 ? "buff" : "debuff";
      const s = Math.ceil(modMs / 1000);
      b.textContent = (codeMod > 0 ? "+" + codeMod : String(codeMod)) + (Math.abs(codeMod) === 1 ? " digit" : " digits") + " (" + s + "s)";
    }
    const cb = $("coverBadge");
    if (coverMs > 0 && !dead) { cb.hidden = false; cb.textContent = "COVER " + Math.ceil(coverMs / 1000) + "s"; }
    else cb.hidden = true;
    const db = $("dashBadge");
    if (dashMs > 0 && !dead) { db.hidden = false; db.textContent = "DASH " + Math.ceil(dashMs / 1000) + "s"; }
    else db.hidden = true;
    const sb = $("sonarBadge");
    if (sonarMs > 0 && !dead) { sb.hidden = false; sb.textContent = "SONAR " + Math.ceil(sonarMs / 1000) + "s"; }
    else sb.hidden = true;
  }
  const sonarDots = [];
  function drawSonar(now) {
    const el = $("sonar");
    if (sonarMs <= 0 || dead) { el.hidden = true; return; }
    el.hidden = false;
    while (sonarDots.length < latestSonar.length) {
      const d = document.createElement("div");
      d.className = "ping";
      el.appendChild(d);
      sonarDots.push(d);
    }
    for (let i = 0; i < sonarDots.length; i++) {
      const d = sonarDots[i];
      if (i >= latestSonar.length) { d.style.display = "none"; continue; }
      const p = latestSonar[i];
      const diff = p.ang - yaw;
      const r = 10 + Math.min(1, p.dist / 14) * 48;
      d.style.display = "block";
      d.style.left = (70 + Math.sin(diff) * r).toFixed(1) + "px";
      d.style.top = (70 - Math.cos(diff) * r).toFixed(1) + "px";
    }
    if (now - lastSonarBeep > 850) {
      lastSonarBeep = now;
      if (latestSonar.length > 0) {
        const nearest = latestSonar[0];
        playTone(1120, 880, 0.09, "sine", 0.14, {
          x: camPos.x + Math.cos(nearest.ang) * nearest.dist,
          y: camPos.y + Math.sin(nearest.ang) * nearest.dist,
          h: 0.5,
        });
      } else {
        playTone(960, 780, 0.08, "sine", 0.06, null);
      }
    }
  }

  // ---------- input ----------
  function submitTyped() {
    if (dead || lockedMs > 0 || typed.length === 0) return;
    sendGuess(typed);
    typed = "";
  }
  function typeDigit(d) {
    if (dead || lockedMs > 0) return;
    initAudio();
    playTone(520 + Number(d) * 35, 520 + Number(d) * 35, 0.045, "sine", 0.12, null);
    typed += d;
    const wantLen = aimedTargetLength();
    if (typed.length >= wantLen) submitTyped();
  }
  // ---------- Esc menu and Tab leaderboard ----------
  function inGame() { return $("start").hidden && !!ws; }
  function openMenu() { if (inGame()) { $("menu").hidden = false; setBoardOpen(false); } }
  function closeMenu() { $("menu").hidden = true; }
  function setBoardOpen(open) { $("board").classList.toggle("open", open); }

  // Back to the start screen, still logged in. Closing the socket makes the server remove us
  // (same as closing the tab). ws = null first, so this socket's own close event stays quiet.
  function leaveGame() {
    const old = ws;
    ws = null;
    clearInterval(inputTimer);
    if (old) old.close(1000, "left the game");
    closeMenu();
    setBoardOpen(false);
    for (const k in keys) keys[k] = false;
    typed = "";
    dead = false;
    $("death").hidden = true;
    lastSpawns = -1; // so the next game jumps the camera to the new spawn point
    if (document.pointerLockElement) document.exitPointerLock();
    $("start").hidden = false;
  }

  // While the mouse is captured, the browser uses Esc to release it and the page never sees the
  // key, so the menu opens when the mouse is released.
  document.addEventListener("pointerlockchange", () => {
    if (!document.pointerLockElement) openMenu();
  });
  $("menuResume").addEventListener("click", () => {
    closeMenu();
    if (renderer.domElement.requestPointerLock) renderer.domElement.requestPointerLock(); // a click may capture the mouse
  });
  $("menuExit").addEventListener("click", leaveGame);
  $("menuLogout").addEventListener("click", () => { leaveGame(); $("logoutBtn").click(); });
  $("menuBtn").addEventListener("click", openMenu);
  $("boardBtn").addEventListener("click", () => setBoardOpen(!$("board").classList.contains("open")));
  addEventListener("blur", () => setBoardOpen(false)); // Tab released in another window

  addEventListener("keydown", (e) => {
    if (!$("start").hidden) return;
    if (e.key === "Escape") { $("menu").hidden ? openMenu() : closeMenu(); return; }
    if (!$("menu").hidden) return; // the menu is open: game keys do nothing
    if (e.key === "Tab") { setBoardOpen(true); e.preventDefault(); return; } // hold Tab: full leaderboard
    initAudio();
    const k = e.key.toLowerCase();
    if (k === "m") { $("soundBtn").click(); return; }
    if (/^[0-9]$/.test(e.key)) { typeDigit(e.key); e.preventDefault(); return; }
    if (e.key === "Enter") { submitTyped(); e.preventDefault(); return; }
    if (e.key === "Backspace") { typed = typed.slice(0, -1); e.preventDefault(); return; }
    if (e.key === "`") { $("debug").hidden = !$("debug").hidden; return; }
    keys[k] = true;
  });
  addEventListener("keyup", (e) => {
    if (e.key === "Tab") setBoardOpen(false);
    keys[e.key.toLowerCase()] = false;
  });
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
  [..."1234567890", "⌫", "⏎"].forEach(d => {
    const b = document.createElement("button"); b.textContent = d; b.type = "button";
    b.addEventListener("click", () => { if (d === "⌫") typed = typed.slice(0, -1); else if (d === "⏎") submitTyped(); else typeDigit(d); });
    $("pad").appendChild(b);
  });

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
  function start() { initAudio(); closeMenu(); $("start").hidden = true; connect(); }
  checkSession();

  // ---------- render loop ----------
  let last = performance.now(), lastDebug = 0;
  function frame(now) {
    const dt = Math.min(0.05, (now - last) / 1000); last = now;
    sendInputIfMoveChanged(now);
    if (!dead && keys.arrowleft) yaw -= TURN_KEYS * dt;
    if (!dead && keys.arrowright) yaw += TURN_KEYS * dt;
    if (dead) {
      const ms = Math.max(0, deathRemainingMs - (now - deathReceivedAt));
      $("deathCount").textContent = (ms / 1000).toFixed(1) + "s";
    }
    lockedMs = Math.max(0, lockedMs - dt * 1000);
    modMs = Math.max(0, modMs - dt * 1000);
    coverMs = Math.max(0, coverMs - dt * 1000);
    dashMs = Math.max(0, dashMs - dt * 1000);
    sonarMs = Math.max(0, sonarMs - dt * 1000);
    dashMix += (((dashMs > 0 && !dead) ? 1 : 0) - dashMix) * Math.min(1, dt * 8);
    tagPulse = Math.max(0, tagPulse - dt * 3.0);
    lavaPulse = Math.max(0, lavaPulse - dt * 1.15);

    // Smooth camera toward server position + walking footsteps (no head-bob bounce) + tag/dash FOV kick
    const k = 1 - Math.exp(-dt * 14);
    const oldCamX = camPos.x, oldCamY = camPos.y;
    if (pred.ready) { // show the prediction directly: it already moves smoothly every frame
      predictMove(dt);
      predHistory.push({ t: now, x: pred.x, y: pred.y });
      while (predHistory.length && now - predHistory[0].t > HISTORY_MS) predHistory.shift();
      camPos.x = pred.x; camPos.y = pred.y;
    } else {
      camPos.x += (camTarget.x - camPos.x) * k; camPos.y += (camTarget.y - camPos.y) * k;
    }
    const myStep = Math.hypot(camPos.x - oldCamX, camPos.y - oldCamY);
    if (!dead && myStep > 0.001) {
      myStepDist += myStep;
      if (myStepDist > 0.72) { myStepDist = 0; playFootstep(camPos.x, camPos.y, true); }
    }
    const eyeY = EYE;
    const targetFov = baseFov + tagPulse * 3.5 + dashMix * 5.5;
    if (Math.abs(camera.fov - targetFov) > 0.05) {
      camera.fov = targetFov;
      camera.updateProjectionMatrix();
    }

    camera.position.set(camPos.x, eyeY, camPos.y);
    camera.lookAt(camPos.x + Math.cos(yaw), eyeY, camPos.y + Math.sin(yaw));
    updateAudioListener();

    // Update shader uniforms
    const tSec = now / 1000;
    worldUniforms.uTime.value = tSec;
    worldUniforms.uPlayerPos.value.set(camPos.x, eyeY, camPos.y);
    worldUniforms.uPlayerDir.value.set(Math.cos(yaw), Math.sin(yaw));
    postUniforms.uTime.value = tSec;
    postUniforms.uLocked.value = lockedMs > 0 ? Math.min(1, lockedMs / 400) : 0;
    postUniforms.uDead.value = dead ? 1 : 0;
    postUniforms.uTagPulse.value = tagPulse;
    postUniforms.uLavaPulse.value = lavaPulse;
    let inLava = false;
    if (!dead) {
      for (const lv of lavaZones) {
        if (Math.hypot(camPos.x - lv.x, camPos.y - lv.y) <= lv.r) { inLava = true; break; }
      }
    }
    postUniforms.uInLava.value = inLava ? 1 : 0;

    let hasReadable = false;
    for (const [id, o] of others) {
      const visible = now - o.seen < 150; // the server stopped sending them: we can't see them any more
      o.group.visible = visible;
      if (now - o.seen > 3000) {
        scene.remove(o.group);
        o.bodyMat.dispose();
        o.ring.material.dispose();
        others.delete(id);
        continue;
      }
      const oldX = o.x, oldY = o.y;
      o.x += (o.tx - o.x) * k; o.y += (o.ty - o.y) * k;
      if (visible) {
        o.stepDist += Math.hypot(o.x - oldX, o.y - oldY);
        if (o.stepDist > 0.65) { o.stepDist = 0; playFootstep(o.x, o.y, false); }
        if (o.code) hasReadable = true;
      }
      o.readableMix += ((o.code ? 1 : 0) - o.readableMix) * k;
      o.bodyMat.uniforms.uReadable.value = o.readableMix;
      if (o.ring.visible) {
        const rs = 0.92 + 0.14 * Math.sin(now / 120);
        o.ring.scale.set(rs, rs, 1);
      }

      const dy = Math.atan2(Math.sin(o.tyaw - o.yaw), Math.cos(o.tyaw - o.yaw)); o.yaw += dy * k;
      o.group.position.set(o.x, Math.abs(Math.sin(now / 160 + id)) * 0.04, o.y);
      o.group.rotation.y = -o.yaw;
      o.pupils.forEach((p, i) => { p.position.z = (i ? 1 : -1) * 0.1 + Math.sin(now / 90 + i * 2 + id) * 0.02; p.position.y = 0.42 + Math.cos(now / 110 + i + id) * 0.02; });
    }
    $("cross").classList.toggle("aimed", !dead && hasReadable);
    for (const [id, item] of pickupMeshes) {
      item.crystal.rotation.y = tSec * 2.2 + id;
      item.crystal.position.y = 0.44 + Math.sin(tSec * 3.2 + id) * 0.08;
    }

    drawTyped();
    drawModBadge();
    drawSonar(now);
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
