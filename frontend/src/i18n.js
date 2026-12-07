// UI translations. Elements carry data-i18n (text), data-i18n-title (title)
// or data-i18n-placeholder; dynamic text goes through t().

export const LANGS = [
    ['zh', '中文'],
    ['ja', '日本語'],
    ['ko', '한국어'],
    ['en', 'English'],
    ['fr', 'Français'],
    ['de', 'Deutsch'],
    ['ru', 'Русский'],
];

const HTML_LANG = {zh: 'zh-CN', ja: 'ja', ko: 'ko', en: 'en', fr: 'fr', de: 'de', ru: 'ru'};

const DICT = {
    zh: {
        unsupported: '当前操作系统的键鼠捕获/注入后端尚未实现，暂时无法启动。',
        server: '服务端', serverSub: '共享本机的键盘鼠标',
        client: '客户端', clientSub: '被另一台电脑控制',
        name: '本机名称', portListen: '监听端口', portServer: '服务端端口',
        password: '配对密码', copyPassword: '复制密码', copy: '复制',
        localAddr: '本机地址', clickToCopy: '点击复制', serverAddr: '服务端地址',
        start: '启动', stop: '停止',
        syncText: '文本复制粘贴', syncTextSub: '切换屏幕时带上复制的文本',
        syncFiles: '文件复制粘贴', syncFilesSub: '复制的文件会传到另一台电脑，直接粘贴',
        closeToTray: '关闭到托盘', closeToTraySub: '点关闭按钮时不退出，继续在后台运行；最小化仍留在任务栏',
        autoStart: '开机自启', autoStartSub: '开机后在登录界面上就开始运行，登录后自动启动',
        layout: '屏幕布局', layoutHint: '把客户端放到本机屏幕的某一侧，鼠标移到那一侧的边缘就切换过去。',
        me: '本机',
        hkLock: '锁定在当前设备', hkLockSub: '锁定后移到屏幕边缘不再切换，再按一次解除',
        hkLocal: '切回本机', hkLocalSub: '在任何时候把键鼠拿回本机',
        disable: '停用', log: '日志', clear: '清空',
        copied: '已复制 {0}', noNetwork: '未检测到网络', pressHotkey: '请按下快捷键…', unset: '未设置',
        none: '（无）', offline: '{0}（离线）', connectFailed: '连接失败：{0}',
        stStopped: '未运行', stLocked: '已锁定 · ', stControlling: '{0}正在控制 {1}',
        stLockedLocal: '已锁定在本机', stClients: '运行中 · {0} 台客户端', stWaiting: '运行中 · 等待客户端',
        stConnecting: '正在连接…', stControlledBy: '正被 {0} 控制', stConnected: '已连接 {0}', stRunning: '运行中',
        noLogs: '暂无日志', language: '语言',
    },
    ja: {
        unsupported: 'このOSのキーボード・マウス取得/入力バックエンドは未実装のため、起動できません。',
        server: 'サーバー', serverSub: 'このPCのキーボードとマウスを共有',
        client: 'クライアント', clientSub: '別のPCから操作される',
        name: 'このPCの名前', portListen: '待ち受けポート', portServer: 'サーバーのポート',
        password: 'ペアリングパスワード', copyPassword: 'パスワードをコピー', copy: 'コピー',
        localAddr: 'このPCのアドレス', clickToCopy: 'クリックでコピー', serverAddr: 'サーバーのアドレス',
        start: '開始', stop: '停止',
        syncText: 'テキストのコピー＆ペースト', syncTextSub: '画面切り替え時にコピーしたテキストを引き継ぐ',
        syncFiles: 'ファイルのコピー＆ペースト', syncFilesSub: 'コピーしたファイルを相手のPCに送り、そのまま貼り付け',
        closeToTray: '閉じるとトレイへ', closeToTraySub: '閉じるボタンで終了せずバックグラウンドで動作。最小化はタスクバーに残ります',
        autoStart: '自動起動', autoStartSub: '起動後ログイン画面から動作し、ログイン後に自動で開始',
        layout: '画面レイアウト', layoutHint: 'クライアントをこの画面のいずれかの辺に配置し、マウスをその端へ動かすと切り替わります。',
        me: 'このPC',
        hkLock: '現在のデバイスにロック', hkLockSub: 'ロック中は画面端に移動しても切り替わりません。もう一度押すと解除',
        hkLocal: 'このPCに戻す', hkLocalSub: 'いつでもキーボードとマウスをこのPCに戻す',
        disable: '無効にする', log: 'ログ', clear: 'クリア',
        copied: '{0} をコピーしました', noNetwork: 'ネットワークが見つかりません', pressHotkey: 'ショートカットを押してください…', unset: '未設定',
        none: '（なし）', offline: '{0}（オフライン）', connectFailed: '接続失敗：{0}',
        stStopped: '停止中', stLocked: 'ロック中 · ', stControlling: '{0}{1} を操作中',
        stLockedLocal: 'このPCにロック中', stClients: '実行中 · クライアント {0} 台', stWaiting: '実行中 · クライアント待ち',
        stConnecting: '接続中…', stControlledBy: '{0} から操作中', stConnected: '{0} に接続済み', stRunning: '実行中',
        noLogs: 'ログはありません', language: '言語',
    },
    ko: {
        unsupported: '현재 운영체제의 키보드/마우스 캡처·입력 백엔드가 아직 구현되지 않아 시작할 수 없습니다.',
        server: '서버', serverSub: '이 PC의 키보드와 마우스를 공유',
        client: '클라이언트', clientSub: '다른 PC에서 제어됨',
        name: '이 PC 이름', portListen: '수신 포트', portServer: '서버 포트',
        password: '페어링 비밀번호', copyPassword: '비밀번호 복사', copy: '복사',
        localAddr: '이 PC 주소', clickToCopy: '클릭하여 복사', serverAddr: '서버 주소',
        start: '시작', stop: '중지',
        syncText: '텍스트 복사·붙여넣기', syncTextSub: '화면 전환 시 복사한 텍스트를 함께 가져감',
        syncFiles: '파일 복사·붙여넣기', syncFilesSub: '복사한 파일을 다른 PC로 전송해 바로 붙여넣기',
        closeToTray: '닫으면 트레이로', closeToTraySub: '닫기 버튼을 눌러도 종료하지 않고 백그라운드에서 실행. 최소화는 작업 표시줄에 유지',
        autoStart: '부팅 시 자동 실행', autoStartSub: '부팅 후 로그인 화면부터 실행되고, 로그인하면 자동 시작',
        layout: '화면 배치', layoutHint: '클라이언트를 이 화면의 한쪽에 배치하면, 마우스를 그쪽 가장자리로 옮길 때 전환됩니다.',
        me: '이 PC',
        hkLock: '현재 장치에 고정', hkLockSub: '고정하면 화면 가장자리로 가도 전환되지 않음. 다시 누르면 해제',
        hkLocal: '이 PC로 돌아오기', hkLocalSub: '언제든 키보드와 마우스를 이 PC로 되돌림',
        disable: '사용 안 함', log: '로그', clear: '지우기',
        copied: '{0} 복사됨', noNetwork: '네트워크를 찾을 수 없음', pressHotkey: '단축키를 누르세요…', unset: '설정 안 됨',
        none: '(없음)', offline: '{0} (오프라인)', connectFailed: '연결 실패: {0}',
        stStopped: '실행 안 함', stLocked: '고정됨 · ', stControlling: '{0}{1} 제어 중',
        stLockedLocal: '이 PC에 고정됨', stClients: '실행 중 · 클라이언트 {0}대', stWaiting: '실행 중 · 클라이언트 대기',
        stConnecting: '연결 중…', stControlledBy: '{0}에서 제어 중', stConnected: '{0}에 연결됨', stRunning: '실행 중',
        noLogs: '로그 없음', language: '언어',
    },
    en: {
        unsupported: 'Keyboard/mouse capture and injection are not implemented for this operating system yet, so KMGo cannot start.',
        server: 'Server', serverSub: "Share this computer's keyboard and mouse",
        client: 'Client', clientSub: 'Be controlled by another computer',
        name: 'Computer name', portListen: 'Listen port', portServer: 'Server port',
        password: 'Pairing password', copyPassword: 'Copy password', copy: 'Copy',
        localAddr: 'Local addresses', clickToCopy: 'click to copy', serverAddr: 'Server address',
        start: 'Start', stop: 'Stop',
        syncText: 'Copy & paste text', syncTextSub: 'Bring copied text along when switching screens',
        syncFiles: 'Copy & paste files', syncFilesSub: 'Copied files are sent to the other computer, ready to paste',
        closeToTray: 'Close to tray', closeToTraySub: 'The close button keeps it running in the background; minimizing still leaves it in the taskbar',
        autoStart: 'Start at boot', autoStartSub: 'Runs from the login screen after boot and starts automatically after login',
        layout: 'Screen layout', layoutHint: 'Place a client on one side of this screen; moving the mouse to that edge switches over.',
        me: 'This PC',
        hkLock: 'Lock to current device', hkLockSub: 'While locked, screen edges do not switch; press again to unlock',
        hkLocal: 'Back to this PC', hkLocalSub: 'Take the keyboard and mouse back at any time',
        disable: 'Disable', log: 'Log', clear: 'Clear',
        copied: 'Copied {0}', noNetwork: 'No network detected', pressHotkey: 'Press a shortcut…', unset: 'Not set',
        none: '(none)', offline: '{0} (offline)', connectFailed: 'Connection failed: {0}',
        stStopped: 'Stopped', stLocked: 'Locked · ', stControlling: '{0}Controlling {1}',
        stLockedLocal: 'Locked to this PC', stClients: 'Running · {0} client(s)', stWaiting: 'Running · waiting for clients',
        stConnecting: 'Connecting…', stControlledBy: 'Controlled by {0}', stConnected: 'Connected to {0}', stRunning: 'Running',
        noLogs: 'No log entries yet', language: 'Language',
    },
    fr: {
        unsupported: "La capture et l'injection clavier/souris ne sont pas encore prises en charge sur ce système ; impossible de démarrer.",
        server: 'Serveur', serverSub: 'Partager le clavier et la souris de cet ordinateur',
        client: 'Client', clientSub: 'Être contrôlé par un autre ordinateur',
        name: "Nom de l'ordinateur", portListen: "Port d'écoute", portServer: 'Port du serveur',
        password: "Mot de passe d'appairage", copyPassword: 'Copier le mot de passe', copy: 'Copier',
        localAddr: 'Adresses locales', clickToCopy: 'cliquer pour copier', serverAddr: 'Adresse du serveur',
        start: 'Démarrer', stop: 'Arrêter',
        syncText: 'Copier-coller du texte', syncTextSub: "Emporter le texte copié lors du changement d'écran",
        syncFiles: 'Copier-coller des fichiers', syncFilesSub: "Les fichiers copiés sont envoyés à l'autre ordinateur, prêts à coller",
        closeToTray: 'Fermer dans la zone de notification', closeToTraySub: "Le bouton fermer laisse l'application tourner en arrière-plan ; la réduction la garde dans la barre des tâches",
        autoStart: 'Lancer au démarrage', autoStartSub: "Fonctionne dès l'écran de connexion et démarre automatiquement après la connexion",
        layout: 'Disposition des écrans', layoutHint: "Placez un client sur un côté de cet écran ; amener la souris sur ce bord bascule vers lui.",
        me: 'Ce PC',
        hkLock: "Verrouiller sur l'appareil actuel", hkLockSub: "Verrouillé, les bords de l'écran ne basculent plus ; appuyez à nouveau pour déverrouiller",
        hkLocal: 'Revenir à ce PC', hkLocalSub: 'Reprendre le clavier et la souris à tout moment',
        disable: 'Désactiver', log: 'Journal', clear: 'Effacer',
        copied: '{0} copié', noNetwork: 'Aucun réseau détecté', pressHotkey: 'Appuyez sur un raccourci…', unset: 'Non défini',
        none: '(aucun)', offline: '{0} (hors ligne)', connectFailed: 'Échec de la connexion : {0}',
        stStopped: 'Arrêté', stLocked: 'Verrouillé · ', stControlling: '{0}Contrôle de {1}',
        stLockedLocal: 'Verrouillé sur ce PC', stClients: 'En cours · {0} client(s)', stWaiting: 'En cours · en attente de clients',
        stConnecting: 'Connexion…', stControlledBy: 'Contrôlé par {0}', stConnected: 'Connecté à {0}', stRunning: 'En cours',
        noLogs: 'Aucune entrée pour le moment', language: 'Langue',
    },
    de: {
        unsupported: 'Tastatur-/Maus-Erfassung und -Eingabe sind für dieses Betriebssystem noch nicht umgesetzt; Start nicht möglich.',
        server: 'Server', serverSub: 'Tastatur und Maus dieses Computers teilen',
        client: 'Client', clientSub: 'Von einem anderen Computer gesteuert werden',
        name: 'Computername', portListen: 'Port', portServer: 'Server-Port',
        password: 'Kopplungspasswort', copyPassword: 'Passwort kopieren', copy: 'Kopieren',
        localAddr: 'Lokale Adressen', clickToCopy: 'zum Kopieren klicken', serverAddr: 'Serveradresse',
        start: 'Starten', stop: 'Stoppen',
        syncText: 'Text kopieren & einfügen', syncTextSub: 'Kopierten Text beim Bildschirmwechsel mitnehmen',
        syncFiles: 'Dateien kopieren & einfügen', syncFilesSub: 'Kopierte Dateien werden zum anderen Computer übertragen und können eingefügt werden',
        closeToTray: 'In den Infobereich schließen', closeToTraySub: 'Schließen beendet nicht, das Programm läuft im Hintergrund weiter; Minimieren bleibt in der Taskleiste',
        autoStart: 'Beim Systemstart ausführen', autoStartSub: 'Läuft schon am Anmeldebildschirm und startet nach der Anmeldung automatisch',
        layout: 'Bildschirmanordnung', layoutHint: 'Platzieren Sie einen Client an einer Seite dieses Bildschirms; die Maus an diesem Rand wechselt hinüber.',
        me: 'Dieser PC',
        hkLock: 'Auf aktuelles Gerät sperren', hkLockSub: 'Gesperrt wechseln die Bildschirmränder nicht; erneut drücken zum Entsperren',
        hkLocal: 'Zurück zu diesem PC', hkLocalSub: 'Tastatur und Maus jederzeit zurückholen',
        disable: 'Deaktivieren', log: 'Protokoll', clear: 'Leeren',
        copied: '{0} kopiert', noNetwork: 'Kein Netzwerk erkannt', pressHotkey: 'Tastenkürzel drücken…', unset: 'Nicht gesetzt',
        none: '(keiner)', offline: '{0} (offline)', connectFailed: 'Verbindung fehlgeschlagen: {0}',
        stStopped: 'Gestoppt', stLocked: 'Gesperrt · ', stControlling: '{0}Steuert {1}',
        stLockedLocal: 'Auf diesen PC gesperrt', stClients: 'Läuft · {0} Client(s)', stWaiting: 'Läuft · wartet auf Clients',
        stConnecting: 'Verbinde…', stControlledBy: 'Gesteuert von {0}', stConnected: 'Verbunden mit {0}', stRunning: 'Läuft',
        noLogs: 'Noch keine Einträge', language: 'Sprache',
    },
    ru: {
        unsupported: 'Захват и эмуляция клавиатуры/мыши для этой ОС пока не реализованы, запуск невозможен.',
        server: 'Сервер', serverSub: 'Делиться клавиатурой и мышью этого компьютера',
        client: 'Клиент', clientSub: 'Управляться другим компьютером',
        name: 'Имя компьютера', portListen: 'Порт прослушивания', portServer: 'Порт сервера',
        password: 'Пароль сопряжения', copyPassword: 'Копировать пароль', copy: 'Копировать',
        localAddr: 'Адреса компьютера', clickToCopy: 'нажмите, чтобы скопировать', serverAddr: 'Адрес сервера',
        start: 'Запустить', stop: 'Остановить',
        syncText: 'Копирование текста', syncTextSub: 'Переносить скопированный текст при смене экрана',
        syncFiles: 'Копирование файлов', syncFilesSub: 'Скопированные файлы передаются на другой компьютер для вставки',
        closeToTray: 'Сворачивать в трей', closeToTraySub: 'Кнопка закрытия оставляет программу работать в фоне; свёрнутое окно остаётся на панели задач',
        autoStart: 'Автозапуск', autoStartSub: 'Работает уже на экране входа и запускается автоматически после входа',
        layout: 'Расположение экранов', layoutHint: 'Поместите клиент с одной из сторон этого экрана — при переходе мыши к этому краю управление переключится.',
        me: 'Этот ПК',
        hkLock: 'Закрепить на текущем устройстве', hkLockSub: 'При закреплении края экрана не переключают; нажмите ещё раз, чтобы снять',
        hkLocal: 'Вернуться на этот ПК', hkLocalSub: 'В любой момент вернуть клавиатуру и мышь',
        disable: 'Отключить', log: 'Журнал', clear: 'Очистить',
        copied: 'Скопировано: {0}', noNetwork: 'Сеть не обнаружена', pressHotkey: 'Нажмите сочетание клавиш…', unset: 'Не задано',
        none: '(нет)', offline: '{0} (не в сети)', connectFailed: 'Ошибка подключения: {0}',
        stStopped: 'Не запущено', stLocked: 'Закреплено · ', stControlling: '{0}Управление {1}',
        stLockedLocal: 'Закреплено на этом ПК', stClients: 'Работает · клиентов: {0}', stWaiting: 'Работает · ожидание клиентов',
        stConnecting: 'Подключение…', stControlledBy: 'Управляется с {0}', stConnected: 'Подключено к {0}', stRunning: 'Работает',
        noLogs: 'Записей пока нет', language: 'Язык',
    },
};

// The choice is stored in the program's settings (the browser storage is
// thrown away with the window); until those are read, follow the system.
function detect() {
    for (const l of navigator.languages || [navigator.language || '']) {
        const base = String(l).toLowerCase().split('-')[0];
        if (DICT[base]) return base;
    }
    return 'zh';
}

let lang = detect();

export const getLang = () => lang;
export const isLang = (code) => !!DICT[code];

export function t(key, ...args) {
    const s = (DICT[lang] && DICT[lang][key]) ?? DICT.zh[key] ?? key;
    return s.replace(/\{(\d+)\}/g, (_, i) => args[i] ?? '');
}

export function applyStatic(root = document) {
    document.documentElement.lang = HTML_LANG[lang];
    for (const el of root.querySelectorAll('[data-i18n]')) el.textContent = t(el.dataset.i18n);
    for (const el of root.querySelectorAll('[data-i18n-title]')) el.title = t(el.dataset.i18nTitle);
    for (const el of root.querySelectorAll('[data-i18n-placeholder]')) el.placeholder = t(el.dataset.i18nPlaceholder);
    const log = document.getElementById('log');
    if (log) log.dataset.empty = t('noLogs');
}

export function setLang(next) {
    if (!DICT[next]) return;
    lang = next;
    applyStatic();
}
