'use strict';
const $ = (id) => document.getElementById(id);
const ko = navigator.language.startsWith('ko');
document.documentElement.lang = ko ? 'ko' : 'en';
const T = ko ? {
  user: '아이디', password: '비밀번호', login: '로그인', showPw: '비밀번호 보기', back: '뒤로', codeTitle: '인증 번호 6자리',
  blockedTitle: '이 주소는 차단됐습니다', blockedSub: (ip) => `로그인을 5번 틀려 ${ip}에서는 로그인할 수 없습니다.`, lockedTitle: '이 계정은 잠겼습니다', lockedSub: '인증 번호를 여러 번 틀려 로그인할 수 없습니다.', again: '다시 시도',
  unmute: '소리 켜기', volume: '소리 크기', mute: '소리 끄기', muted: '꺼짐', full: '전체 화면', stats: '디버그', logout: '로그아웃',
  apps: { closed: '닫힘', preparing: '준비 중', running: '실행 중', active: '보는 중', failed: '실행 실패', stopping: '종료 중', stopped: '', stop: '종료', confirm: (n) => `${n} 앱을 끝낼까요? 진행 중인 작업이 멈춥니다. 앱을 끄지 않고 Chrome으로 돌아가려면 메뉴에서 Chrome을 누르세요.`,
    wait: (n) => `${n} 앱을 여는 중입니다. (첫 실행 시 앱 설치로 인해 몇 분 걸릴 수 있습니다.)`, hidden: '숨은 창이 있습니다. 여기를 눌러 주세요.', away: (n) => `${n} 창을 최소화했습니다. 다시 열려면 여기를 눌러 주세요.`, error: (n) => `${n} 앱을 열지 못했습니다. 서버의 인터넷 연결과 디스크 공간을 확인하고 다시 시도하세요.` },
  wrong: (n) => `로그인 정보가 맞지 않습니다.${n ? ` ${n}번 더 틀리면 차단됩니다.` : ''}`, wrongCode: (n) => `인증 번호가 맞지 않습니다. 앱에 새로 나온 번호를 넣으세요.${n ? ` ${n}번 더 틀리면 차단됩니다.` : ''}`, net: '서버에 연결할 수 없습니다. 잠시 뒤 다시 시도하세요.',
  d: {
    play: '내 화면', draw: '원격 Chrome', encode: '영상 인코딩', gfx: '화면 그리기', cpu: '서버 CPU', rate: '화질(전송량)', net: '네트워크', loss: '손실 / 버림 / 멈춤', limit: '자동 조절',
    drawn: (n, hz) => `${n} fps 그림 (화면 ${hz} Hz)`, gpu: 'GPU 가속', soft: 'CPU 처리', max: '한도', buffer: '버퍼', orig: '원본', relayed: '중계(TURN)',
    note: { none: 'GPU를 찾지 못함', unsupported: '이 GPU로는 인코딩할 수 없음', 'nvidia-toolkit': 'NVIDIA를 쓰려면 서버에서 sudo remote-browser nvidia 실행', 'nvidia-reboot': 'NVIDIA를 쓰려면 서버 재부팅 필요', 'nvidia-driver': 'NVIDIA 드라이버를 읽지 못함', 'nvidia-unsupported': 'NVIDIA 드라이버가 이 카드를 지원하지 않음', 'nvidia-error': 'NVIDIA 연결 실패, 서버에서 sudo remote-browser nvidia로 원인 확인', slow: (n) => `GPU가 1080p ${n} fps로 느려서 CPU 사용` },
    gfxNote: { off: '서버에서 sudo remote-browser gpu on으로 켤 수 있음', nodevice: '쓸 수 있는 Intel/AMD GPU가 없음', failed: 'GPU로 그리지 못해 CPU로 전환됨', ready: '지금 화면은 GPU를 쓰지 않음 (앱이 필요할 때 씀)' },
    limited: '서버 속도에 맞춰 영상 해상도나 프레임을 낮춤', full: '없음',
  },
  f: {
    down: '내려받기', save: '다시 받기', drop: '지우기', dropAsk: (n) => `${n} 파일을 받지 않고 서버에서 지울까요?`,
    pick: '원격 Chrome이 파일을 기다립니다.', pickApp: (a) => `${a}에서 보낼 파일을 골라 주세요.`, here: '서버 파일', pickDir: '원격 Chrome이 폴더를 기다립니다.', choose: '파일 고르기', chooseDir: '폴더 고르기', cancel: '취소',
    up: (n, p) => `파일 ${n}개 올리는 중 ${p}%`, fail: '파일을 올리지 못했습니다. 연결을 확인하고 다시 시도하세요.', space: '서버의 디스크 공간이 부족해 파일을 올리지 못했습니다.', bad: (n) => `이름 때문에 올릴 수 없는 파일입니다: ${n}`,
  },
  names: { chrome: 'Chrome', claude: 'Claude', kakao: '카카오톡' },
  menu: '메뉴', keyboard: '키보드', appsTitle: '앱', hintMouse: '마우스를 오른쪽 아래 구석으로 가져가면 메뉴 단추가 나옵니다.', hintTouch: '이 손잡이를 누르면 메뉴가 열립니다. 화면을 건드리면 잠깐 나타납니다.',
  alerts: { on: '새 메시지 알림 켜기', off: '새 메시지 알림 끄기', text: '새 메시지가 왔습니다.', done: '알림을 켰습니다. 다른 탭이나 창을 보고 있을 때 새 메시지가 오면 알려 드립니다. 이 탭은 열어 두세요. 방금 시험 알림을 보냈습니다. 보이지 않으면 이 기기의 설정에서 브라우저 알림이 꺼져 있거나 방해 금지 모드인지 확인해 주세요.', sample: '새 메시지가 오면 이렇게 알려 드립니다.', stopped: '알림을 껐습니다.',
    https: '알림은 https 주소로 접속해야 쓸 수 있습니다.', none: '이 브라우저는 알림을 지원하지 않습니다.', denied: '브라우저가 알림을 막고 있습니다. 주소창 옆의 사이트 설정에서 알림을 허용한 뒤 다시 켜 주세요.' },
  desk: { folder: '받은 파일 폴더 열기', none: '지울 받은 파일이 없습니다', clear: (n, s) => `받은 파일 모두 지우기 (${n}개, ${s})`,
    ask: (n, s) => `서버에 남은 받은 파일 ${n}개(${s})를 지울까요? 내 PC에 받은 파일은 그대로 있습니다. 대화방에서 다시 열려면 새로 받아야 하며, 보관 기간이 지난 파일은 다시 받을 수 없습니다.`,
    yes: '지우기', no: '취소', done: (n) => `받은 파일 ${n}개를 지웠습니다.`, failed: '파일을 지우지 못했습니다. 다시 시도해 주세요.' },
  gone: '열려 있는 Chrome 창이 없습니다.', openChrome: 'Chrome 열기',
  insecure: '지금은 암호화되지 않은 연결입니다.', useHttps: 'HTTPS로 접속', connecting: '연결하는 중…', retry: '연결이 끊겼습니다. 다시 연결하는 중…',
  relay: '영상을 중계하는 서버(TURN)에 연결되지 않습니다. 이 네트워크가 막고 있거나 서버의 인터넷 연결에 문제가 있을 수 있습니다.',
  tunnel: '영상 연결이 되지 않습니다. Cloudflare 터널로 접속했다면 영상 중계를 설정해야 합니다. 서버에서 실행하세요: sudo remote-browser cloudflare',
  media: (p) => `영상 연결이 되지 않습니다. 서버의 ${p}번 포트(UDP 또는 TCP)가 열려 있는지 확인하세요.`,
} : {
  user: 'Username', password: 'Password', login: 'Log in', showPw: 'Show password', back: 'Back', codeTitle: '6-digit code',
  blockedTitle: 'This address is blocked', blockedSub: (ip) => `You cannot log in from ${ip} after 5 wrong tries.`, lockedTitle: 'This account is locked', lockedSub: 'You cannot log in after too many wrong codes.', again: 'Try again',
  unmute: 'Turn on sound', volume: 'Volume', mute: 'Mute', muted: 'Muted', full: 'Full screen', stats: 'Debug', logout: 'Log out',
  apps: { closed: 'Closed', preparing: 'Preparing', running: 'Running', active: 'Viewing', failed: 'Failed', stopping: 'Quitting', stopped: '', stop: 'Quit', confirm: (n) => `Quit ${n}? Work in progress will stop. To go back to Chrome without quitting, choose Chrome in the menu.`,
    wait: (n) => `Opening ${n}. (The first launch may take a few minutes while the app is installed.)`, hidden: 'Some windows are hidden. Click here to show them.', away: (n) => `${n} is minimized. Click here to open it again.`, error: (n) => `Could not open ${n}. Check the server's internet connection and disk space, then try again.` },
  wrong: (n) => `Those login details are not correct.${n ? ` ${n} more wrong ${n === 1 ? 'try' : 'tries'} and this address is blocked.` : ''}`, wrongCode: (n) => `That code is not correct. Enter the newest code from your app.${n ? ` ${n} more wrong ${n === 1 ? 'try' : 'tries'} and this address is blocked.` : ''}`, net: 'Cannot reach the server. Try again shortly.',
  d: {
    play: 'My screen', draw: 'Remote Chrome', encode: 'Video encoding', gfx: 'Drawing', cpu: 'Server CPU', rate: 'Quality (bitrate)', net: 'Network', loss: 'Lost / dropped / freezes', limit: 'Auto adjust',
    drawn: (n, hz) => `${n} fps drawn (${hz} Hz display)`, gpu: 'GPU accelerated', soft: 'on CPU', max: 'limit', buffer: 'buffer', orig: 'original', relayed: 'relayed (TURN)',
    note: { none: 'no GPU found', unsupported: 'this GPU cannot encode', 'nvidia-toolkit': 'to use NVIDIA, run sudo remote-browser nvidia on the server', 'nvidia-reboot': 'reboot the server to use NVIDIA', 'nvidia-driver': 'cannot read the NVIDIA driver', 'nvidia-unsupported': 'the NVIDIA driver does not support this card', 'nvidia-error': 'NVIDIA failed, run sudo remote-browser nvidia on the server to see why', slow: (n) => `GPU too slow: ${n} fps at 1080p` },
    gfxNote: { off: 'enable on the server with sudo remote-browser gpu on', nodevice: 'no usable Intel/AMD GPU', failed: 'GPU drawing failed, switched to CPU', ready: 'this view does not use the GPU (the app uses it when needed)' },
    limited: 'Video resolution or frame rate lowered to match server speed', full: 'None',
  },
  f: {
    down: 'Download', save: 'Download again', drop: 'Delete', dropAsk: (n) => `Delete ${n} from the server without downloading it?`,
    pick: 'The remote Chrome is waiting for a file.', pickApp: (a) => `Choose files for ${a}.`, here: 'Server files', pickDir: 'The remote Chrome is waiting for a folder.', choose: 'Choose files', chooseDir: 'Choose a folder', cancel: 'Cancel',
    up: (n, p) => `Uploading ${n} ${n === 1 ? 'file' : 'files'}: ${p}%`, fail: 'The upload failed. Check your connection and try again.', space: 'The upload failed because the server is out of disk space.', bad: (n) => `This file cannot be uploaded because of its name: ${n}`,
  },
  names: { chrome: 'Chrome', claude: 'Claude', kakao: 'KakaoTalk' },
  menu: 'Menu', keyboard: 'Keyboard', appsTitle: 'Apps', hintMouse: 'Move the mouse to the bottom right corner to show the menu button.', hintTouch: 'Tap this handle to open the menu. It appears for a moment when you touch the screen.',
  alerts: { on: 'Turn on message alerts', off: 'Turn off message alerts', text: 'You have a new message.', done: 'Alerts are on. You will be notified of new messages while you are in another tab or window. Keep this tab open. A test notification was just sent. If you do not see it, check that this device allows notifications from your browser and is not in do-not-disturb mode.', sample: 'New messages will show up like this.', stopped: 'Alerts are off.',
    https: 'Alerts only work over https.', none: 'This browser does not support notifications.', denied: 'Your browser is blocking notifications. Allow them in the site settings next to the address bar, then turn alerts on again.' },
  desk: { folder: 'Open received files', none: 'No received files to delete', clear: (n, s) => `Delete all received files (${n}, ${s})`,
    ask: (n, s) => `Delete the ${n} received files (${s}) left on the server? Files already on your device stay. To open them in a chat again you must download them again, and expired files cannot be downloaded.`,
    yes: 'Delete', no: 'Cancel', done: (n) => `Deleted ${n} received files.`, failed: 'Could not delete the files. Try again.' },
  gone: 'No Chrome window is open.', openChrome: 'Open Chrome',
  insecure: 'This connection is not encrypted.', useHttps: 'Switch to HTTPS', connecting: 'Connecting…', retry: 'Connection lost. Reconnecting…',
  relay: 'Cannot reach the video relay (TURN). This network may block it, or the server may have lost its internet connection.',
  tunnel: 'Video cannot connect. If you came through a Cloudflare Tunnel, set up the video relay on the server: sudo remote-browser cloudflare',
  media: (p) => `Video cannot connect. Check that port ${p} (UDP or TCP) is open on the server.`,
};
document.querySelectorAll('[data-t]').forEach((e) => { e.textContent = T[e.dataset.t]; });

const video = $('video'), keys = $('keys'), screenEl = $('screen');
const mac = /Mac|iPhone|iPad/.test(navigator.platform);
let ws, pc, retry = 0, retryTimer, mediaTimer, active = false;

/* ---------- 로그인 ---------- */
async function boot() {
  let st;
  try { st = await (await fetch('api/status')).json(); } catch { setTimeout(boot, 2000); return; }
  $('b-logout').hidden = !st.auth;
  if (st.ok) return startScreen();
  active = false;
  screenEl.hidden = true;
  $('login').hidden = false;
  $('user-row').hidden = !st.user;
  $('code-user').textContent = T.back;
  $('b-eye').setAttribute('aria-label', T.showPw);
  if (!window.isSecureContext) {
    $('insecure').hidden = false;
    $('https-link').href = 'https://' + location.host + '/';
  }
  (st.user ? $('user') : $('password')).focus();
}

// 비밀번호 → (2단계 인증을 켠 계정은) 인증 번호 → 화면. 여러 번 틀리면 차단됐다고 알린다.
const code = $('code'), cells = [...document.querySelectorAll('#otp i')];
let step = 'password', checking = false;
function showStep(name) {
  step = name;
  for (const n of ['password', 'code', 'blocked']) $('step-' + n).hidden = n !== name;
  $('login-error').textContent = '';
  setCode('');
  $('otp').classList.remove('bad');
  if (name === 'code') $('code-user').textContent = $('user').value.trim() || T.back;
  ({ password: $('password'), code, blocked: $('blocked-title') })[name].focus();
}
function setCode(v) {
  if (code.value !== v) code.value = v;
  cells.forEach((c, i) => { c.textContent = v[i] || ''; c.classList.toggle('on', i === v.length); });
}
let sent = '';
code.addEventListener('input', () => {
  if (checking) { setCode(sent); return; }
  const v = code.value.replace(/\D/g, '').slice(0, 6);
  setCode(v);
  if (v) { $('otp').classList.remove('bad'); $('login-error').textContent = ''; }
  if (v.length === 6) $('login-form').requestSubmit();
});
// 칸마다 하나씩 보이므로 커서는 늘 끝에 둔다.
document.addEventListener('selectionchange', () => {
  const n = code.value.length;
  if (document.activeElement === code && (code.selectionStart !== n || code.selectionEnd !== n)) code.setSelectionRange(n, n);
});

$('login-form').addEventListener('submit', async (e) => {
  e.preventDefault();
  if (checking || step === 'blocked' || (step === 'code' && code.value.length < 6)) return;
  const err = $('login-error');
  checking = true;
  sent = code.value;
  $('b-login').disabled = true;
  $('otp').classList.add('busy');
  setEye(false); // 브라우저가 비밀번호로 알아보고 저장할 수 있게
  err.textContent = '';
  let next;
  try {
    const r = await fetch('api/login', {
      method: 'POST', headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ user: $('user').value, password: $('password').value, code: sent }),
    });
    const b = r.ok ? {} : await r.json();
    next = () => {
      if (r.ok) { $('password').value = ''; showStep('password'); startScreen(); return; }
      switch (b.error) {
        case 'otp': showStep('code'); break;
        case 'otp-wrong':
          showStep('code');
          $('otp').classList.add('bad');
          err.textContent = T.wrongCode(b.left);
          break;
        case 'blocked': case 'otp-blocked': {
          const ip = b.error === 'blocked';
          $('blocked-title').textContent = ip ? T.blockedTitle : T.lockedTitle;
          $('blocked-sub').textContent = ip ? T.blockedSub(b.ip) : T.lockedSub;
          showStep('blocked');
          break;
        }
        default:
          showStep('password');
          $('password').select();
          err.textContent = T.wrong(b.left);
      }
    };
  } catch { next = () => { setCode(''); err.textContent = T.net; }; }
  checking = false;
  $('b-login').disabled = false;
  $('otp').classList.remove('busy');
  next();
});

function setEye(on) {
  $('password').type = on ? 'text' : 'password';
  $('b-eye').setAttribute('aria-pressed', on);
}
$('b-eye').onclick = () => { setEye($('password').type === 'password'); $('password').focus(); };
$('b-back').onclick = () => { if (!checking) showStep('password'); };
$('b-again').onclick = () => showStep('password');

$('b-logout').onclick = async () => {
  active = false;
  await fetch('api/logout', { method: 'POST' }).catch(() => {});
  location.reload();
};

/* ---------- 연결 ---------- */
function startScreen() {
  $('login').hidden = true;
  screenEl.hidden = false;
  active = true;
  notice(T.connecting);
  connect();
  keys.focus();
  showHint();
}

function notice(t) { $('notice').textContent = t || ''; }
function send(o) { if (ws && ws.readyState === 1) ws.send(JSON.stringify(o)); }
const viewSize = () => ({ w: Math.round(screenEl.clientWidth), h: Math.round(screenEl.clientHeight) });

// 서버가 업데이트됐으면 열려 있던 옛 화면을 새로 받는다. 같은 버전으로는 한 번만 시도한다.
const version = new URL(document.currentScript.src).searchParams.get('v');
function outdated(st) {
  if (!version || !st.v || st.v === version || sessionStorage.reloaded === st.v) return false;
  sessionStorage.reloaded = st.v;
  location.reload();
  return true;
}

function connect() {
  clearTimeout(retryTimer);
  const s = ws = new WebSocket(location.href.replace(/^http/, 'ws').replace(/[?#].*$/, '').replace(/[^/]*$/, 'ws'));
  s.onopen = () => { retry = 0; send({ t: 'ice' }); sendLook(); };
  s.onmessage = (e) => onMessage(JSON.parse(e.data));
  s.onclose = async () => {
    if (s !== ws || !active) return;
    closePeer();
    notice(T.retry);
    try {
      const st = await (await fetch('api/status')).json();
      if (outdated(st)) return;
      if (!st.ok) return boot(); // 세션이 만료되면 로그인 화면으로
    } catch { /* 서버가 아직 꺼져 있음 */ }
    retryTimer = setTimeout(connect, Math.min(500 * 2 ** retry++, 5000));
  };
}

function closePeer() {
  clearTimeout(mediaTimer);
  if (pc) { pc.onconnectionstatechange = null; pc.close(); pc = null; }
}

// iceServers는 도메인 이름으로 접속했고 서버에 영상 중계(TURN)를 설정했을 때만 있다.
async function negotiate(iceServers) {
  closePeer();
  const p = pc = new RTCPeerConnection({ iceServers });
  p.onicecandidate = (e) => { if (p === pc && e.candidate && /^(srflx|relay)$/.test(e.candidate.type)) send({ t: 'cand', s: e.candidate.candidate }); };
  const stream = new MediaStream();
  for (const kind of ['video', 'audio']) {
    const r = p.addTransceiver(kind, { direction: 'recvonly' }).receiver;
    // 버퍼를 짧게 두어 반응 속도를 지키면서 작은 흔들림은 흡수한다.
    if ('jitterBufferTarget' in r) r.jitterBufferTarget = 40;
  }
  // 서버가 보내는 지연 측정 패킷에 최근 수신 속도를 붙여 바로 되돌려 준다.
  const probe = p.createDataChannel('probe', { ordered: false, maxRetransmits: 0 });
  probe.onmessage = (e) => { if (probe.readyState === 'open') probe.send(e.data + ' ' + recvKbps); };
  p.ontrack = (e) => {
    stream.addTrack(e.track);
    if (video.srcObject !== stream) video.srcObject = stream;
    play();
  };
  p.onconnectionstatechange = () => {
    if (p !== pc) return;
    if (p.connectionState === 'connected') { clearTimeout(mediaTimer); notice(''); }
    if (p.connectionState === 'disconnected') {
      notice(T.retry);
      // 브라우저가 실패로 판단하기까지는 오래 걸린다. 잠깐 끊긴 것이 아니면 새로 연결한다.
      setTimeout(() => { if (p === pc && p.connectionState === 'disconnected') send({ t: 'ice' }); }, 5000);
    }
    if (p.connectionState === 'failed') { notice(T.retry); setTimeout(() => { if (p === pc) send({ t: 'ice' }); }, 1000); }
  };
  mediaTimer = setTimeout(() => notice(iceServers.length ? T.relay : /[a-z]/i.test(location.hostname) && !location.port ? T.tunnel : T.media(location.port || '8080')), 12000);
  const offer = await p.createOffer();
  offer.sdp = offer.sdp.replace(/(a=fmtp:\d+ [^\r\n]*useinbandfec=1)/g, '$1;stereo=1');
  await p.setLocalDescription(offer);
  send({ t: 'offer', sdp: p.localDescription.sdp, host: location.hostname, ...viewSize() });
}

async function onMessage(m) {
  if (m.w) { desk = { w: m.w, h: m.h }; fitKeyboard(); }
  if (m.t === 'answer' && pc) await pc.setRemoteDescription({ type: 'answer', sdp: m.sdp });
  else if (m.t === 'ice') negotiate(m.servers || []);
  else if (m.t === 'error') setTimeout(() => send({ t: 'ice' }), 2000);
  else if (m.t === 'cursor') screenEl.style.cursor = m.img ? `url(data:image/png;base64,${m.img}) ${m.x} ${m.y}, default` : 'none';
  else if (m.t === 'clip') setClipboard(m.s);
  else if (m.t === 'ime') { remoteIme = m.on; imeLive = m.live; if (remoteIme) keys.classList.remove('floating'); remoteFocus(m.on && !m.live); }
  else if (m.t === 'hidden') hiddenWindows(m.app);
  else if (m.t === 'away') toast(T.apps.away(T.names[m.app]), 15000, () => { act({ id: m.app }, 'open'); keys.focus(); });
  else if (m.t === 'desk') deskMenu(m);
  else if (m.t === 'alert') showAlert(m.app, m.img);
  else if (m.t === 'gone') { chromeGone = m.on; showGone(); }
  else if (m.t === 'app') { appId = m.id; deskMenu(null); showGone(); document.title = T.names[m.id] || m.id; waitApp(null); }
  else if (m.t === 'stat') server = m;
  else if (m.t === 'file') gotFile(m);
  else if (m.t === 'filedone') { const c = cards.get(m.id); if (c) { cards.delete(m.id); c.remove(); } }
  else if (m.t === 'pick') askFiles(m);
  else if (m.t === 'pickend') endPick(m.id);
}

async function play() {
  try {
    video.muted = vol.off;
    await video.play();
    $('unmute').hidden = true;
  } catch (e) {
    if (e.name !== 'NotAllowedError') return;
    video.muted = true; // 브라우저가 클릭 전 소리 재생을 막은 경우
    $('unmute').hidden = false;
    video.play().catch(() => {});
  }
}
function unmute() {
  if (!$('unmute').hidden) { video.muted = vol.off; video.play().catch(() => {}); $('unmute').hidden = true; }
}
$('unmute').onclick = () => { unmute(); keys.focus(); };

/* ---------- 소리 크기 ---------- */
// 이 브라우저에서만 바뀐다. 같이 보는 다른 사람의 소리에는 영향이 없다.
const vol = { level: 100, off: false };
try { Object.assign(vol, JSON.parse(localStorage.getItem('volume'))); } catch { /* 저장된 값이 없음 */ }
function showVolume() {
  const off = vol.off || !vol.level;
  video.volume = vol.level / 100;
  $('volume').value = vol.off ? 0 : vol.level;
  $('volume').ariaLabel = T.volume;
  $('level').textContent = vol.off ? 0 : vol.level;
  $('volume').ariaValueText = off ? T.muted : vol.level + '%';
  $('b-mute').ariaLabel = $('b-mute').title = off ? T.unmute : T.mute;
  $('b-mute').innerHTML = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M11 5 6 9H3v6h3l5 4z" fill="currentColor"/>${off ? '<path d="m16 9 6 6m0-6-6 6"/>' : '<path d="M15.500 8.500a5 5 0 0 1 0 7"/>' + (vol.level > 50 ? '<path d="M18.500 5.500a9 9 0 0 1 0 13"/>' : '')}</svg>`;
}
function setVolume(level, off) {
  Object.assign(vol, { level, off });
  localStorage.setItem('volume', JSON.stringify(vol));
  video.muted = off;
  $('unmute').hidden = true;
  video.play().catch(() => {});
  showVolume();
}
$('volume').oninput = (e) => { const v = +e.target.value; setVolume(v || vol.level, !v); };
$('volume').onchange = () => keys.focus();
$('b-mute').onclick = () => { setVolume(vol.level || 100, !vol.off); keys.focus(); };
showVolume();

let sizeTimer;
new ResizeObserver(() => {
  clearTimeout(sizeTimer);
  sizeTimer = setTimeout(() => { if (active) send({ t: 'size', ...viewSize() }); }, 250);
}).observe(screenEl);

/* ---------- 마우스 ---------- */
// 원격 화면의 실제 크기. 서버가 느리면 영상은 이보다 작게 올 수 있다.
let desk = null;
function pos(e) {
  const bw = screenEl.clientWidth, bh = screenEl.clientHeight;
  const { w: vw, h: vh } = desk || { w: video.videoWidth || bw, h: video.videoHeight || bh };
  const top = shift; // 모바일 키보드 때문에 밀어 올린 만큼
  const k = Math.min(bw / vw, bh / vh);
  const clamp = (v, max) => Math.max(0, Math.min(max - 1, Math.round(v)));
  return { x: clamp((e.clientX - (bw - vw * k) / 2) / k, vw), y: clamp((e.clientY - top - (bh - vh * k) / 2) / k, vh) };
}
const onUI = (e) => e.target.closest('#bar, #b-menu, #unmute, #files, #gone, #toast, #desk');
screenEl.addEventListener('pointermove', (e) => {
  if (e.pointerType === 'touch') fingerMove(e);
  else { nearCorner(e); if (!onUI(e)) send({ t: 'm', ...pos(e) }); }
});
screenEl.addEventListener('pointerdown', (e) => {
  flushClipboard();
  setTouch(e.pointerType === 'touch');
  if (onUI(e)) return;
  e.preventDefault();
  deskMenu(null);
  if (panelOpen()) return togglePanel(false); // 바깥을 누르면 닫기만 하고 원격에는 보내지 않는다
  if (touch) peek(3000);
  unmute();
  screenEl.setPointerCapture(e.pointerId);
  // 한글 조합 중에 클릭하면 조합하던 글자를 먼저 확정한다.
  if (keys.classList.contains('composing')) keys.blur();
  keys.style.left = Math.min(e.clientX, screenEl.clientWidth - 120) + 'px';
  keys.style.top = Math.min(e.clientY + 14, screenEl.clientHeight - 30) + 'px';
  keys.focus({ preventScroll: true });
  deskAt = [e.clientX, e.clientY];
  if (touch) fingerDown(e);
  else send({ t: 'b', b: e.button, d: true, ...pos(e) });
});
screenEl.addEventListener('pointerup', (e) => {
  if (e.pointerType === 'touch') fingerUp(e);
  else if (!onUI(e)) send({ t: 'b', b: e.button, d: false, ...pos(e) });
});
screenEl.addEventListener('pointercancel', () => { if (finger) clearTimeout(finger.timer); finger = null; send({ t: 'up' }); });
screenEl.addEventListener('contextmenu', (e) => e.preventDefault());
let wx = 0, wy = 0;
screenEl.addEventListener('wheel', (e) => {
  e.preventDefault();
  const unit = e.deltaMode === 1 ? 30 : e.deltaMode === 2 ? 600 : 1;
  wx += e.deltaX * unit; wy += e.deltaY * unit;
  const x = Math.trunc(wx / 90), y = Math.trunc(wy / 90);
  if (x || y) { wx -= x * 90; wy -= y * 90; send({ t: 'w', x, y }); }
}, { passive: false });

/* ---------- 터치 화면 ---------- */
// 손가락으로 쓸 때는 원격 입력창을 눌렀을 때만 화면 키보드를 연다. 나머지 시간에는
// inputmode=none으로 포커스만 두어 키보드가 가리지 않게 한다.
const ios = /iP(hone|ad|od)/.test(navigator.userAgent) || (mac && navigator.maxTouchPoints > 1);
const EMPTY = '    '; // 빈칸이 있어야 화면 키보드의 지우기를 알아챌 수 있다
let touch = false, tapTime = 0, tapY = 0, keyboard = false, kbTimer, shift = 0;
function clearKeys() {
  keys.value = typed = touch ? EMPTY : '';
  if (touch) keys.setSelectionRange(EMPTY.length, EMPTY.length);
}
function setTouch(on) {
  if (on === touch) return;
  touch = on;
  document.documentElement.classList.toggle('touch', on);
  keys.inputMode = on ? 'none' : 'text';
  keyboard = false;
  clearKeys();
  fitKeyboard();
}
function setKeyboard(on) {
  clearTimeout(kbTimer);
  keyboard = on;
  $('b-keys').ariaPressed = String(on);
  // 이미 포커스가 있으면 브라우저가 키보드를 다시 열지 않으므로 포커스를 옮겼다가 되돌린다.
  keys.blur();
  keys.inputMode = on ? 'text' : 'none';
  clearKeys();
  keys.focus({ preventScroll: true });
}
function tapped(y) {
  tapY = y;
  tapTime = Date.now();
  clearTimeout(kbTimer);
  if (!remoteIme || imeLive) return; // 입력창을 눌렀다면 서버가 곧 알려 준다. 알 수 없는 앱에서는 메뉴의 키보드로 연다
  // 이미 입력창에 있었다. iOS는 누른 순간에만 키보드를 열어 주고, 다른 곳은 입력창을 벗어났는지 기다려 본다.
  if (ios) { if (!keyboard) setKeyboard(true); } else kbTimer = setTimeout(() => { if (remoteIme) setKeyboard(true); }, 300);
}
function remoteFocus(on) {
  if (!touch) return;
  clearTimeout(kbTimer);
  if (on) { if (!keyboard && Date.now() - tapTime < 2000) setKeyboard(true); }
  else if (keyboard) kbTimer = setTimeout(() => setKeyboard(false), 300); // 옆 입력창으로 옮기면 곧 다시 켜진다
}
// 키보드가 화면을 가리면 누른 자리가 보이게 원격 화면을 밀어 올린다. 원격 화면의 크기는 바꾸지 않는다.
function fitKeyboard() {
  const v = window.visualViewport;
  if (!v || !screenEl.clientHeight) return;
  const hidden = touch && v.scale < 1.05 ? Math.max(0, screenEl.clientHeight - v.height) : 0;
  const open = hidden > 80;
  const k = desk ? screenEl.clientHeight / desk.h : 1;
  shift = open ? v.offsetTop - Math.min(hidden, Math.max(0, tapY * k + 70 - v.height)) : 0;
  video.style.transform = shift ? `translateY(${shift}px)` : '';
  screenEl.style.setProperty('--kb', open ? `${Math.max(0, hidden - v.offsetTop)}px` : '0px');
}
if (window.visualViewport) for (const t of ['resize', 'scroll']) visualViewport.addEventListener(t, fitKeyboard);

// 짧게 누르면 클릭, 밀면 스크롤, 길게 누르면 오른쪽 클릭, 길게 누른 채 움직이면 끌기.
const NOTCH = 120; // 원격 Chrome이 휠 한 칸에 움직이는 픽셀
let finger = null, gliding = 0, restX = 0, restY = 0;
function scrollRemote(dx, dy) {
  const k = desk ? Math.min(screenEl.clientWidth / desk.w, screenEl.clientHeight / desk.h) : 1;
  restX += dx / k; restY += dy / k;
  const x = Math.round(restX / NOTCH), y = Math.round(restY / NOTCH);
  if (x || y) { restX -= x * NOTCH; restY -= y * NOTCH; send({ t: 'w', x, y }); }
}
function fingerDown(e) {
  if (finger) return; // 두 번째 손가락
  const f = finger = { id: e.pointerId, x: e.clientX, y: e.clientY, p: pos(e), t: e.timeStamp, vx: 0, vy: 0, axis: '', mode: gliding ? 'stop' : 'tap' };
  cancelAnimationFrame(gliding);
  gliding = 0;
  send({ t: 'm', ...f.p });
  if (f.mode === 'tap') f.timer = setTimeout(() => { f.mode = 'hold'; if (navigator.vibrate) navigator.vibrate(15); }, 500);
}
function fingerMove(e) {
  const f = finger;
  if (!f || e.pointerId !== f.id) return;
  const dx = f.x - e.clientX, dy = f.y - e.clientY;
  if (f.mode === 'drag') return send({ t: 'm', ...pos(e) });
  if (f.mode !== 'scroll') {
    if (Math.hypot(dx, dy) < 10) return;
    clearTimeout(f.timer);
    if (f.mode === 'hold') {
      f.mode = 'drag';
      send({ t: 'b', b: 0, d: true, ...f.p });
      return send({ t: 'm', ...pos(e) });
    }
    f.mode = 'scroll';
    // 거의 곧게 밀었으면 옆으로 흔들리지 않게 한 방향으로만 움직인다.
    f.axis = Math.abs(dy) > Math.abs(dx) * 2 ? 'y' : Math.abs(dx) > Math.abs(dy) * 2 ? 'x' : '';
    restX = restY = 0;
  }
  const mx = f.axis === 'y' ? 0 : dx, my = f.axis === 'x' ? 0 : dy, dt = Math.max(1, e.timeStamp - f.t);
  f.vx = f.vx * 0.6 + (mx / dt) * 0.4;
  f.vy = f.vy * 0.6 + (my / dt) * 0.4;
  f.x = e.clientX; f.y = e.clientY; f.t = e.timeStamp;
  scrollRemote(mx, my);
}
function fingerUp(e) {
  const f = finger;
  if (!f || e.pointerId !== f.id) return;
  finger = null;
  clearTimeout(f.timer);
  const click = (b) => { send({ t: 'b', b, d: true, ...f.p }); send({ t: 'b', b, d: false, ...f.p }); };
  if (f.mode === 'tap') { click(0); tapped(f.p.y); }
  else if (f.mode === 'hold') click(2);
  else if (f.mode === 'drag') send({ t: 'b', b: 0, d: false, ...pos(e) });
  else if (f.mode === 'scroll' && e.timeStamp - f.t < 80) glide(f.vx, f.vy);
}
// 손을 떼도 조금 더 미끄러진다. 다시 대면 멈춘다.
function glide(vx, vy) {
  let last = performance.now();
  const step = (now) => {
    const dt = Math.min(50, now - last), slow = 0.997 ** dt;
    last = now;
    vx *= slow; vy *= slow;
    if (Math.hypot(vx, vy) < 0.08) { gliding = 0; return; }
    scrollRemote(vx * dt, vy * dt);
    gliding = requestAnimationFrame(step);
  };
  gliding = requestAnimationFrame(step);
}

/* ---------- 메뉴 ---------- */
// 영상을 볼 때 거슬리지 않게 평소에는 숨겨 두고, 찾을 때만 단추나 손잡이를 잠깐 보여 준다.
let peekTimer, hintTimer;
const panelOpen = () => !$('bar').hidden;
function peek(ms) {
  clearTimeout(peekTimer);
  $('b-menu').classList.add('show');
  peekTimer = setTimeout(() => $('b-menu').classList.remove('show'), ms);
}
function nearCorner(e) {
  if (panelOpen() || e.buttons) return; // 끌고 있을 때는 방해하지 않는다
  const x = screenEl.clientWidth - e.clientX, y = screenEl.clientHeight - e.clientY;
  // 단추가 나온 뒤에는 구석에서 단추까지 가는 동안 사라지지 않게 한다.
  if (x < 90 && y < ($('b-menu').classList.contains('show') ? 160 : 70)) peek(1200);
}
function togglePanel(on) {
  $('bar').hidden = !on;
  $('b-menu').ariaExpanded = String(on);
  clearTimeout(peekTimer);
  $('b-menu').classList.remove('show');
  if (!on) return;
  hideHint();
  localStorage.setItem('menu', '1');
  renderApps();
}
// 메뉴를 한 번도 열지 않은 사람에게만 접속한 직후에 알려 준다.
function showHint() {
  if (localStorage.getItem('menu')) return;
  $('hint').textContent = touch ? T.hintTouch : T.hintMouse;
  $('hint').hidden = false;
  peek(8000);
  hintTimer = setTimeout(hideHint, 8000);
}
function hideHint() { clearTimeout(hintTimer); $('hint').hidden = true; }
$('b-menu').ariaLabel = $('b-menu').title = T.menu;
$('b-menu').onclick = () => togglePanel(true);
// 손잡이는 누르거나 안쪽으로 밀어도 열린다.
let pull = null;
$('b-menu').addEventListener('pointerdown', (e) => { pull = e.clientX; });
$('b-menu').addEventListener('pointermove', (e) => { if (touch && pull !== null && pull - e.clientX > 14) { pull = null; togglePanel(true); } });
for (const t of ['pointerup', 'pointercancel']) $('b-menu').addEventListener(t, () => { pull = null; });
// 누를 때 포커스가 단추로 넘어가면 화면 키보드가 닫혔다가 다시 열린다.
for (const id of ['b-menu', 'bar']) $(id).addEventListener('mousedown', (e) => { if (e.target.id !== 'volume') e.preventDefault(); });
document.addEventListener('keydown', (e) => {
  if (e.key !== 'Escape' || !panelOpen()) return;
  e.preventDefault();
  e.stopPropagation();
  togglePanel(false);
  keys.focus();
}, true);
$('b-keys').onclick = () => { togglePanel(false); setKeyboard(!keyboard); };

/* ---------- 키보드 ---------- */
const US = {
  Backquote: '`~', Minus: '-_', Equal: '=+', BracketLeft: '[{', BracketRight: ']}', Backslash: '\\|', Semicolon: ';:',
  Quote: '\'"', Comma: ',<', Period: '.>', Slash: '/?', Space: '  ',
};
'1!2@3#4$5%6^7&8*9(0)'.match(/../g).forEach((p) => { US['Digit' + p[0]] = p; });
for (const c of 'abcdefghijklmnopqrstuvwxyz') US['Key' + c.toUpperCase()] = c + c.toUpperCase();
const NAMED = /^(Escape|Backspace|Tab|Enter|Control(Left|Right)|Shift(Left|Right)|Alt(Left|Right)|Meta(Left|Right)|F\d+|Home|End|PageUp|PageDown|Arrow\w+|Insert|Delete|ContextMenu|Numpad\w+)$/;
const down = new Set();
const mapCode = (c) => (mac && c.startsWith('Meta') ? 'ControlLeft' : c); // Mac의 Cmd는 원격에서 Ctrl
const press = (c) => { c = mapCode(c); down.add(c); send({ t: 'k', c, d: true }); };
const release = (c) => { if (down.delete(c)) send({ t: 'k', c, d: false }); };
// 창을 오가면 Ctrl 같은 키의 눌림 상태가 어긋날 수 있어 키를 보낼 때마다 맞춘다.
function syncMods(e) {
  if (/^(Control|Shift|Alt|Meta)/.test(e.code)) return;
  for (const [name, on] of [['Control', e.ctrlKey || (mac && e.metaKey)], ['Shift', e.shiftKey], ['Alt', e.altKey && !mac]]) {
    const held = down.has(name + 'Left') || down.has(name + 'Right');
    if (on && !held) press(name + 'Left');
    else if (!on && held) { release(name + 'Left'); release(name + 'Right'); }
  }
}
const text = (s) => { if (s) send({ t: 'x', s }); };

keys.addEventListener('keydown', (e) => {
  flushClipboard();
  unmute();
  if (e.isComposing || e.keyCode === 229) return; // 입력기가 처리 중
  if (/^(HangulMode|HanjaMode|KanaMode|Lang\d|Convert|NonConvert|CapsLock|NumLock|AltGraph|Process|Dead)/.test(e.key) || e.code === 'Lang1' || e.code === 'Lang2') return;
  // iPhone의 한글은 앞 글자를 지우고 다시 쓰는 식으로 조합하므로 입력 칸의 변화로 읽는다.
  if (touch && ios && !e.ctrlKey && !e.metaKey && (e.key.length === 1 || e.key === 'Backspace' || e.key === 'Enter')) return;
  syncMods(e);
  const cmd = e.ctrlKey || (mac && e.metaKey);
  if (cmd && e.code === 'KeyV') return; // 아래 paste 이벤트에서 처리
  if (e.key.length > 1) {
    if (NAMED.test(e.code)) { e.preventDefault(); press(e.code); }
    return;
  }
  e.preventDefault();
  if (cmd || e.metaKey || (e.altKey && !mac)) return press(e.code);
  if (US[e.code] && US[e.code][e.shiftKey ? 1 : 0] === e.key) press(e.code);
  else text(e.key); // 다른 자판 배열, CapsLock, 숫자 키패드
});
keys.addEventListener('keyup', (e) => {
  const c = mapCode(e.code);
  // Mac은 Cmd를 누른 동안 다른 키의 keyup을 보내지 않는다.
  if (mac && e.code.startsWith('Meta')) { down.clear(); send({ t: 'up' }); return; }
  release(c);
});
function releaseAll() { if (down.size) { down.clear(); send({ t: 'up' }); } }
window.addEventListener('blur', releaseAll);
document.addEventListener('visibilitychange', () => { if (document.hidden) releaseAll(); });
keys.addEventListener('blur', () => setTimeout(() => {
  if (touch && document.activeElement !== keys) { // 키보드의 '완료'를 눌러 닫았다. 다시 열리지 않게 한다
    keyboard = false;
    keys.inputMode = 'none';
    $('b-keys').ariaPressed = 'false';
  }
  if (active && document.hasFocus() && !onUI({ target: document.activeElement })) keys.focus({ preventScroll: true });
}, 0));

// 한글은 내 컴퓨터의 입력기로 조합한다. 조합 중인 글자는 원격 입력창에 바로 보이고,
// 원격에 글자를 받을 입력창이 없을 때만 클릭한 자리에 임시로 띄운다.
let remoteIme = false, imeLive = false;
keys.addEventListener('compositionstart', () => {
  keys.classList.add('composing');
  keys.classList.toggle('floating', !remoteIme);
  keys.style.width = '40px';
});
keys.addEventListener('compositionupdate', (e) => {
  keys.style.width = 20 + e.data.length * 18 + 'px';
  if (remoteIme) send({ t: 'ime', s: e.data });
});
keys.addEventListener('compositionend', (e) => {
  keys.classList.remove('composing', 'floating');
  keys.style.width = '1px';
  send({ t: 'imc', s: e.data });
  clearKeys();
});
keys.addEventListener('input', (e) => {
  if (e.isComposing) return;
  if (touch) return typedOnGlass();
  if (e.inputType === 'insertText') text(e.data);
  else if (e.inputType === 'insertLineBreak') text('\n');
  keys.value = '';
});

// 화면 키보드는 어떤 키를 눌렀는지 알려 주지 않는 경우가 많아 입력 칸이 바뀐 만큼을 보낸다.
let typed = '';
function typedOnGlass() {
  const was = [...typed], now = [...keys.value];
  let n = 0;
  while (n < was.length && n < now.length && was[n] === now[n]) n++;
  for (let i = n; i < was.length; i++) { press('Backspace'); release('Backspace'); }
  text(now.slice(n).join(''));
  typed = keys.value;
  // iPhone은 앞 글자를 보고 한글을 조합하므로 줄이 끝날 때까지 남겨 둔다.
  if (!ios || typed.length < EMPTY.length || typed.endsWith('\n') || typed.length > 200) clearKeys();
}

/* ---------- 클립보드 ---------- */
let pendingClip = null;
keys.addEventListener('paste', (e) => {
  e.preventDefault();
  send({ t: 'paste', s: e.clipboardData.getData('text/plain') });
});
function setClipboard(s) {
  pendingClip = s;
  if (navigator.clipboard && document.hasFocus()) navigator.clipboard.writeText(s).then(() => { if (pendingClip === s) pendingClip = null; }, () => {});
}
// HTTP 접속에서는 클릭이나 키 입력 순간에만 복사할 수 있어 그때까지 미룬다.
function flushClipboard() {
  if (pendingClip === null) return;
  const s = pendingClip;
  pendingClip = null;
  const a = document.createElement('textarea');
  a.value = s;
  a.style.cssText = 'position:fixed;opacity:0';
  document.body.append(a);
  a.select();
  document.execCommand('copy');
  a.remove();
  keys.focus({ preventScroll: true });
}

/* ---------- 앱 ---------- */
// 창을 모두 닫거나 최소화하면 빈 화면만 남으므로 다시 여는 방법을 보여 준다.
let chromeGone = false, appId = 'chrome', goneTimer;
function showGone() {
  clearTimeout(goneTimer);
  if (chromeGone && appId === 'chrome') goneTimer = setTimeout(() => { $('gone').hidden = false; }, 1200);
  else $('gone').hidden = true;
}
$('b-chrome').onclick = () => { act({ id: 'chrome' }, 'open'); keys.focus(); };
async function getApps() {
  try { const r = await fetch('api/apps'); if (r.ok) return (await r.json()).map((a) => ({ ...a, name: T.names[a.id] || a.name })); } catch { /* 서버가 아직 꺼져 있음 */ }
  return [];
}
const act = (a, what) => fetch(`api/apps/${a.id}/${what}`, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ scale: devicePixelRatio }) }).then((r) => r.ok, () => false);
let toastTimer, waitTimer;
function toast(t, ms, onclick) { // onclick을 주면 누를 수 있는 안내가 된다
  clearTimeout(toastTimer);
  $('toast').replaceChildren(onclick ? button(t, () => { toast(''); onclick(); }) : t);
  if (ms) toastTimer = setTimeout(() => toast(''), ms);
}
// 앱의 창이 나타나면 서버가 화면을 바꾸고 알려 준다. 그때까지 상태를 보여 준다.
let hiddenAt = -1e9;
function hiddenWindows(id) { // 최소화하거나 덮여서 안 보이는 창이 생겼다. 자주 알리면 거슬린다
  if (performance.now() - hiddenAt < 60000 || $('toast').textContent) return;
  hiddenAt = performance.now();
  toast(T.apps.hidden, 10000, () => openApp({ id, name: T.names[id], active: true }));
}
// 앱의 빈 곳을 오른쪽 클릭(길게 누르기)하면 서버에 쌓인 받은 파일을 정리하는 메뉴를 그 자리에 띄운다.
let deskAt = [0, 0];
function deskMenu(m) {
  const box = $('desk');
  box.hidden = !m;
  if (!m) return;
  const size = sizeText(m.size), close = () => { deskMenu(null); keys.focus({ preventScroll: true }); };
  const place = () => { // 화면 밖으로 나가지 않게 한다
    box.style.left = Math.max(8, Math.min(deskAt[0], screenEl.clientWidth - box.offsetWidth - 8)) + 'px';
    box.style.top = Math.max(8, Math.min(deskAt[1], screenEl.clientHeight - box.offsetHeight - 8)) + 'px';
  };
  const clear = button(m.n ? T.desk.clear(m.n, size) : T.desk.none, () => {
    const yes = button(T.desk.yes, async () => {
      close();
      const r = await fetch(`api/apps/${m.app}/clear`, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: '{}' }).then((r) => r.ok && r.json(), () => null);
      toast(r ? T.desk.done(r.n) : T.desk.failed, 6000);
    }), row = el('div', '', 'row');
    yes.className = 'danger';
    row.append(yes, button(T.desk.no, close));
    box.replaceChildren(el('p', T.desk.ask(m.n, size)), row);
    place();
  });
  clear.disabled = !m.n;
  const alerts = button(alertsOn() ? T.alerts.off : T.alerts.on, () => { close(); setAlerts(!alertsOn()); });
  box.replaceChildren(alerts, button(T.desk.folder, () => { close(); act({ id: m.app }, 'folder'); }), clear);
  place();
}
// 앱에 새 메시지가 오면 이 브라우저의 알림으로 알린다. 켜고 끄는 것은 브라우저마다 따로 기억한다.
const canAlert = () => isSecureContext && 'Notification' in window;
const alertsOn = () => canAlert() && Notification.permission === 'granted' && localStorage.getItem('alerts') === '1';
// 서버는 보고 있지 않은 사람에게만 알린다.
const sendLook = () => send({ t: 'look', d: !document.hidden && document.hasFocus(), b: alertsOn() ? 1 : 0 });
let worker = null; // 휴대폰의 Chrome은 서비스 워커로만 알림을 띄울 수 있다
function readyAlerts() {
  if (alertsOn() && !worker && navigator.serviceWorker) worker = navigator.serviceWorker.register('sw.js').then(() => navigator.serviceWorker.ready).catch(() => null);
}
async function setAlerts(on) {
  if (on) {
    if (!isSecureContext) return toast(T.alerts.https, 8000);
    if (!canAlert()) return toast(T.alerts.none, 8000);
    if (await Notification.requestPermission() !== 'granted') return toast(T.alerts.denied, 12000);
  }
  localStorage.setItem('alerts', on ? '1' : '0');
  readyAlerts();
  sendLook();
  toast(on ? T.alerts.done : T.alerts.stopped, on ? 15000 : 8000);
  if (on) notify('kakao', { body: T.alerts.sample, tag: 'sample' });
}
async function showAlert(id, img) { // img는 카카오톡 알림 창의 사진. 보낸 사람과 내용이 들어 있다
  if (!alertsOn()) return;
  const how = { body: T.alerts.text, tag: id, renotify: true };
  if (img) how.image = `data:image/png;base64,${img}`;
  notify(id, how);
}
async function notify(id, how) {
  Object.assign(how, { icon: `icons/${id}.png`, data: id });
  const reg = await worker;
  if (reg) return reg.showNotification(T.names[id], how);
  const n = new Notification(T.names[id], how);
  n.onclick = () => { window.focus(); n.close(); act({ id }, 'open'); };
}
navigator.serviceWorker?.addEventListener('message', (e) => { if (Object.hasOwn(T.names, e.data?.open)) act({ id: e.data.open }, 'open'); });
readyAlerts();
for (const e of ['focus', 'blur']) window.addEventListener(e, sendLook);
document.addEventListener('visibilitychange', sendLook);
function waitApp(a) {
  clearInterval(waitTimer);
  toast('');
  if (!a) return;
  toast(T.apps.wait(a.name));
  waitTimer = setInterval(async () => {
    const now = (await getApps()).find((x) => x.id === a.id);
    if (now && now.state === 'failed') { waitApp(null); toast(T.apps.error(a.name), 8000); }
  }, 2000);
}
async function openApp(a) {
  togglePanel(false);
  keys.focus();
  if (a.active && a.id === 'claude') return; // 창이 하나뿐이다
  if (a.id !== 'chrome' && !a.active) waitApp(a); // 보는 중이면 숨은 창을 모두 꺼낸다
  if (!await act(a, 'open')) { waitApp(null); toast(T.apps.error(a.name), 8000); }
}
let appsTimer;
async function renderApps() {
  clearTimeout(appsTimer);
  const list = await getApps();
  if (!panelOpen()) return;
  appsTimer = setTimeout(renderApps, 2000); // 열어 둔 동안 상태가 바뀔 수 있다
  const now = JSON.stringify(list);
  if (!list.length || now === $('apps').dataset.now) return;
  $('apps').dataset.now = now;
  $('apps').replaceChildren(...list.map((a) => {
    const row = el('div'), b = button('', () => openApp(a)), icon = el('img');
    icon.src = `icons/${a.id}.png`;
    icon.alt = ''; // 이름이 바로 옆에 있다
    b.className = 'open';
    b.ariaCurrent = String(a.active);
    b.append(icon, el('span', a.name), el('small', a.id === 'chrome' && a.state === 'stopped' ? T.apps.closed : a.active ? T.apps.active : a.id === 'chrome' ? '' : T.apps[a.state]));
    row.append(b);
    if (a.id !== 'chrome' && a.state === 'running') {
      const x = button(T.apps.stop, () => { togglePanel(false); if (confirm(T.apps.confirm(a.name))) act(a, 'stop'); keys.focus(); });
      x.className = 'stop';
      row.append(x);
    }
    return row;
  }));
}

/* ---------- 파일 주고받기 ---------- */
const cards = new Map();
const sizeText = (n) => (n >= 2 ** 30 ? `${(n / 2 ** 30).toFixed(1)} GB` : n >= 2 ** 20 ? `${(n / 2 ** 20).toFixed(1)} MB` : `${Math.ceil(n / 1024)} KB`);
function el(tag, text, cls) {
  const e = document.createElement(tag);
  if (text) e.textContent = text;
  if (cls) e.className = cls;
  return e;
}
function button(text, onclick) { const b = el('button', text); b.onclick = onclick; return b; }

// 서버에 다 받아진 파일을 이 브라우저의 다운로드로 넘긴다. 끝까지 받으면 서버가 알려 준다.
function gotFile(m) {
  if (cards.has(m.id)) return cards.get(m.id).save(); // 받다가 끊겼으니 다시 받는다
  const url = `api/files/${m.id}`, card = el('div', '', 'card');
  const save = () => { const a = el('a'); a.href = url; a.download = m.name; a.click(); };
  const row = el('div', '', 'row');
  row.append(button(T.f.save, () => { save(); keys.focus(); }), button(T.f.drop, async () => {
    if (confirm(T.f.dropAsk(m.name))) await fetch(url, { method: 'DELETE' }).catch(() => {});
    keys.focus();
  }));
  card.append(el('p', `${T.f.down}: ${m.name} (${sizeText(m.size)})`), row);
  card.save = save;
  cards.set(m.id, card);
  $('files').append(card);
  save();
}

const picks = new Map();
function endPick(id) {
  const p = picks.get(id);
  if (!p) return;
  picks.delete(id);
  p.stop = true;
  if (p.xhr) p.xhr.abort();
  p.card.remove();
  keys.focus();
}
const answer = (id, body) => fetch(`api/uploads/${id}`, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) });
function cancelPick(id) { answer(id, { ok: false }).catch(() => {}); endPick(id); }

// 원격 Chrome의 파일 선택을 이 컴퓨터의 파일 선택 창으로 대신한다.
function askFiles(m) {
  if (picks.has(m.id)) return;
  const input = el('input'), card = el('div', '', 'card ask'), row = el('div', '', 'row');
  const p = { card, xhr: null, stop: false };
  input.type = 'file';
  input.hidden = true;
  input.multiple = m.multiple;
  input.webkitdirectory = m.dir;
  if (m.accept && !m.dir) input.accept = m.accept;
  input.onchange = () => { if (input.files.length) upload(m, p, [...input.files]); };
  input.oncancel = () => cancelPick(m.id);
  const choose = button(m.dir ? T.f.chooseDir : T.f.choose, () => input.click());
  row.append(choose);
  if (m.app) row.append(button(T.f.here, () => { answer(m.id, { here: true }).catch(() => {}); endPick(m.id); })); // 앱의 창이 다시 나온다
  row.append(button(T.f.cancel, () => cancelPick(m.id)));
  card.append(el('p', m.dir ? T.f.pickDir : m.app ? T.f.pickApp(m.app) : T.f.pick), row, input);
  picks.set(m.id, p);
  $('files').append(card);
  // 방금 클릭했다면 바로 창이 열린다. 브라우저가 막으면 버튼을 눌러야 한다.
  if (!navigator.userActivation || navigator.userActivation.isActive) input.click();
  choose.focus();
}

const CHUNK = 8 * 2 ** 20;
function putChunk(p, url, blob, onprogress) {
  return new Promise((done) => {
    const x = p.xhr = new XMLHttpRequest();
    x.open('PUT', url);
    x.setRequestHeader('Content-Type', 'application/octet-stream');
    x.upload.onprogress = (e) => onprogress(e.loaded);
    x.onloadend = () => done(x.status);
    x.send(blob);
  });
}
async function upload(m, p, files) {
  const total = files.reduce((n, f) => n + f.size, 0), bar = el('progress'), text = el('p');
  const show = (n) => { bar.value = total ? n / total : 1; text.textContent = T.f.up(files.length, Math.floor(bar.value * 100)); };
  p.card.replaceChildren(text, bar, button(T.f.cancel, () => cancelPick(m.id)));
  let sent = 0;
  show(0);
  const fail = (t) => { cancelPick(m.id); toast(t, 10000); };
  for (const [i, f] of files.entries()) {
    const name = m.dir ? f.webkitRelativePath : f.name;
    let off = 0;
    do {
      const blob = f.slice(off, off + CHUNK), url = `api/uploads/${m.id}?i=${i}&off=${off}&name=${encodeURIComponent(name)}`;
      let code = 0;
      // 잠깐 끊겨도 이어서 보낸다.
      for (let tries = 0; tries < 6 && !p.stop; tries++) {
        if (tries) await new Promise((r) => setTimeout(r, 1000 * tries));
        code = await putChunk(p, url, blob, (n) => show(sent + Math.min(n, blob.size)));
        if (code >= 200 && code < 500 || code === 507) break;
      }
      if (p.stop) return;
      if (code !== 200) return fail(code === 507 ? T.f.space : code === 400 ? T.f.bad(name) : T.f.fail);
      off += blob.size;
      sent += blob.size;
      show(sent);
    } while (off < f.size);
  }
  const r = await answer(m.id, { ok: true, size: total }).catch(() => null);
  if (p.stop) return;
  if (r && r.ok) endPick(m.id);
  else fail(T.f.fail);
}

/* ---------- 도구 막대와 연결 정보 ---------- */
$('b-full').hidden = !document.fullscreenEnabled; // iPhone은 지원하지 않는다
document.addEventListener('fullscreenchange', () => { $('b-full').ariaPressed = String(!!document.fullscreenElement); });
$('b-full').onclick = async () => {
  togglePanel(false);
  if (document.fullscreenElement) { await document.exitFullscreen(); }
  else {
    await document.documentElement.requestFullscreen().catch(() => {});
    // Ctrl+T, Ctrl+W 같은 키도 원격으로 보낸다 (Chrome/Edge, HTTPS에서만 가능).
    if (navigator.keyboard && navigator.keyboard.lock) navigator.keyboard.lock().catch(() => {});
  }
  keys.focus();
};
// 한 번 켜 두면 다음에 접속해도 보인다.
$('stats').hidden = localStorage.getItem('debug') !== '1';
$('b-stats').ariaPressed = String(!$('stats').hidden);
$('b-stats').onclick = () => {
  const off = $('stats').hidden = !$('stats').hidden;
  localStorage.setItem('debug', off ? '0' : '1');
  $('b-stats').ariaPressed = String(!off);
  keys.focus();
};
function renderStats(s, sv) {
  if ($('stats').hidden) return;
  const d = T.d, gpu = (on, maker) => (on ? d.gpu + (maker ? ` · ${maker}` : '') : d.soft);
  const [why, n] = (sv.gpuNote || '').split(':'), note = d.note[why];
  const small = desk && desk.w > s.width;
  const rows = [[d.play, `${s.fps} fps · ${s.width}×${s.height}${small ? ` (${d.orig} ${desk.w}×${desk.h})` : ''}`]];
  if (sv.enc) rows.push(
    [d.draw, d.drawn(sv.drawn, sv.hz)],
    [d.encode, `${sv.captured} fps · ${gpu(sv.hw, sv.encGPU)} (${sv.enc})${note ? ' · ' + (n ? note(n) : note) : ''}`],
    [d.gfx, gpu(sv.chromeGPU, sv.drawGPU) + (!sv.chromeGPU && d.gfxNote[sv.drawNote] ? ` · ${d.gfxNote[sv.drawNote]}` : '')],
    [d.cpu, `${sv.cpu}%`],
    [d.limit, sv.limited ? d.limited : d.full],
  );
  rows.push(
    [d.rate, `${s.mbps} Mbps (${d.max} ${((s.target || 0) / 1000).toFixed(1)})`],
    [d.net, `${s.rtt} ms · ${d.buffer} ${s.buffer} ms · ${s.proto.toUpperCase()}${s.relayed ? ` · ${d.relayed}` : ''}`],
    [d.loss, `${s.lost} / ${s.dropped} / ${s.freezes}`],
  );
  $('stats').replaceChildren(...rows.flatMap(([k, v]) => {
    const t = document.createElement('dt'), b = document.createElement('dd');
    t.textContent = k; b.textContent = v;
    return [t, b];
  }));
}

let recvKbps = 0, lastRecv = null;
setInterval(async () => {
  const p = pc;
  if (!p || p.connectionState !== 'connected') { lastRecv = null; return; }
  (await p.getStats()).forEach((r) => {
    if (r.type !== 'inbound-rtp' || r.kind !== 'video') return;
    if (lastRecv && r.timestamp > lastRecv.timestamp) recvKbps = Math.max(0, Math.round((r.bytesReceived - lastRecv.bytesReceived) * 8 / (r.timestamp - lastRecv.timestamp)));
    lastRecv = r;
  });
}, 250);

let server = {}, last = null, freezes = 0, pending = [];
setInterval(async () => {
  if (!pc || pc.connectionState !== 'connected') { last = null; return; }
  let v, a, rtt = 0, proto = '', relayed = false;
  const all = await pc.getStats();
  all.forEach((r) => {
    if (r.type === 'inbound-rtp') { if (r.kind === 'video') v = r; else a = r; }
    if (r.type === 'transport' && r.selectedCandidatePairId) {
      const cp = all.get(r.selectedCandidatePairId);
      if (cp) { rtt = (cp.currentRoundTripTime || 0) * 1000; const lc = all.get(cp.localCandidateId) || {}, rc = all.get(cp.remoteCandidateId) || {}; proto = rc.protocol || ''; relayed = lc.candidateType === 'relay' || rc.candidateType === 'relay'; }
    }
  });
  if (!v) return;
  send({ t: 'stat' });
  if (last) {
    const dt = (v.timestamp - last.timestamp) / 1000;
    // 멈춘 화면은 일부러 초당 몇 장만 보내므로 끊김으로 세지 않는다. 서버 수치가 늦게 오니 3초 뒤에 판단한다.
    pending.push(Math.max(0, v.freezeCount - last.freezeCount));
    if (server.captured < 20) pending = [];
    else if (pending.length > 3) freezes += pending.shift();
    const n = v.jitterBufferEmittedCount - last.jitterBufferEmittedCount;
    window.rbStats = {
      fps: Math.round((v.framesDecoded - last.framesDecoded) / dt), width: v.frameWidth, height: v.frameHeight,
      mbps: +((v.bytesReceived - last.bytesReceived) * 8 / dt / 1e6).toFixed(1), rtt: Math.round(rtt), proto, relayed,
      buffer: n ? Math.round((v.jitterBufferDelay - last.jitterBufferDelay) / n * 1000) : 0,
      dropped: v.framesDropped, lost: v.packetsLost, freezes, audioLost: a ? a.concealedSamples : 0,
      target: server.kbps, enc: server.enc, server,
    };
    renderStats(window.rbStats, server);
  }
  last = v;
}, 1000);

if (matchMedia('(pointer: coarse)').matches) setTouch(true);
boot();
