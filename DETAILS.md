# 目录与文件职责

```
cmd/ucu/main.go              命令行入口：mcp、call、tools、doctor、setup、log、pause、resume、stop、daemon
cmd/ucu/requests.go          ucu requests：把等用户处理的事告诉接入的程序（不写进帮助，不给智能体看）
cmd/ucu/replay.go            record 与 replay：开始和结束录制，按角色和标签重新定位后回放
cmd/ucu/system_darwin.go     命令行里和系统有关的部分：是不是从图标打开的、权限相关的帮助和 ucu setup、ucu extension 显示扩展文件夹和加载步骤
internal/
  version/version.go         版本号，以及用来识别守护进程的“程序身份”
  identity/                  UCU 的身份：包标识、浏览器通信名、扩展公钥、命令名（见 docs/release.md）
    identity.env             包标识（也是数据目录名和钥匙串条目前缀）、浏览器通信名、扩展公钥、命令和接入名、团队编号、发布地址；Makefile 和脚本也读它
    identity.go              编译时嵌入 identity.env，扩展编号由公钥算出
  daemon/
    daemon.go                守护进程：unix socket、单实例锁、空闲退出、AppKit 主循环；一条连接上的工具调用并行执行，按请求编号回复；连接断开或客户端取消某次调用时，这次调用不再等用户；工具内部出错只让该次调用失败；各种退出方式共用一个收尾
    client.go                客户端：连接、按身份替换旧守护进程（自己的程序文件已被更新换掉时不替换）、自动启动；多个调用共用一条连接，各自按编号等回复；不等了就告诉守护进程取消
    update.go                自动更新的时机：每小时看一次是否该检查，空闲时或“立即更新”时安装，交给新版本并确认它接手，失败时拿回锁和通信文件
    proc_darwin.go           单实例锁、日志重定向、启动守护进程（经 LaunchServices）、取本地连接对端的进程号
    permissions_darwin.go    ucu doctor 里的权限和 ucu setup
  update/                    自动更新（见 docs/updates.md）
    update.go                更新源、每天一次的检查、下载（核对大小和摘要）、版本比较
    verify.go                校验下载的程序：包标识、版本号、团队的开发者身份签名、公证
    install.go               复制到 UCU.app 旁边，原子对换；新版不接手时换回
  mcp/server.go              MCP stdio 服务（JSON-RPC），把调用转发给守护进程；智能体取消调用时转告守护进程，不再回复
  l10n/                      界面文字的翻译：按 UCU 或系统的语言读 Localizable.strings，Go 和原生界面共用（见 docs/localization.md）
    l10n.go                  查译文、带参数的文字
    l10n_darwin.go           从 UCU.app 的资源里读
  journal/journal.go         动作日志：每次调用一行 JSON，文字只记长度（批量调用的各步也一样），网址去掉查询参数；按文件位置跟随新记录
  browser/                   浏览器扩展的连接
    hub.go                   守护进程一侧：保存扩展的连接，发送标签页命令并等待回复
    commands.go              扩展的每条命令各自的参数和返回结构（字段名与 background.js 一致）
    host.go                  本机通信程序（由 Chrome 启动，在扩展和守护进程之间中转，握手报文由命令入口用守护进程的请求结构生成）；扩展文件的落地
    register_darwin.go       清单写进 Chrome 的文件夹，浏览器进程号取父进程，随 UCU.app 带的扩展
  control/                   用户的决定：不依赖界面细节的策略部分
    config.go                设置文件（暂停快捷键、危险操作确认、始终允许和始终拒绝的应用与网站）
    sites.go                 网站的决定可以覆盖整个主域名（按公共后缀表算），“允许所有网站”，窗口里手动添加的网站；拒绝优先于任何允许
    origin.go                网站的写法：方括号的第六版网际地址、中文域名转编码形式、默认端口（引擎和窗口共用）
    control.go               应用授权（规则一改，按规则回答还在等的授权）、暂停、锁屏检查、危险操作倒计时、支付页面确认、交给用户
    status.go                菜单栏面板和窗口的状态与选项处理
    activity.go              每个会话最近在哪个应用做什么（“正在操作”）
    risk.go                  危险操作的标签和支付页面地址的识别
    banners.go               横幅的排队：屏幕放得下才显示，其余的等前面的关掉；倒计时的排在前面；每个横幅的时间从显示时算起
    requests.go              等用户处理的事：Mac 面板和接入方共用的请求、订阅、回答；等它的调用都放弃了就撤回
    system.go                系统弹窗：巡检发现、每个框各自的后台任务、发给接入方的卡片
    sysorigin.go             系统弹窗的请求者：从系统日志找，只认唯一的一个
    sysanswer.go             执行接入方的答复：按按钮、填密码、看框是否接受
    hosted.go                系统设置里没有界面元素的密码框：从截图识别、重读、真实键盘填写
    rules.go                 始终允许的规则和共用的密码：钥匙串存取、自动填入
  agents/agents.go           在窗口里一键接入 Claude Code（MCP）、Codex（config.toml）、Antigravity（mcp_config.json）、pi（mcp.json）
  agents/find_darwin.go      Claude Code、Codex 装在哪里、接入时写哪个 ucu 命令
  agents/connect.go          接入一个智能体，以及正在接入的状态
  fileutil/fileutil.go       整文件写入（写到一半失败时原文件不变）
  fileutil/app_darwin.go     程序所在的 UCU.app
  engine/                    工具逻辑，与具体系统接口无关的部分
    engine.go                调用入口（每次调用带着智能体是否还在等）、每个应用轮流执行、让步于用户、光标调用、动作前的准备；会察觉电脑操作的应用名单（只用截图和事件操作）
    target.go                应用和窗口解析：按名称、包标识或进程号找应用，按编号或标题找窗口，没有窗口时请应用打开一个
    tools.go                 工具目录：名称、描述、参数结构；每个工具怎样过用户的控制、是否不占应用地等待、是否录制、回放时是否重新定位、写进应用的是哪个参数
    state.go                 元素列表格式化、变化摘要
    snapshot.go              状态选项；先读取窗口（元素树、截图、文字识别、其他窗口、最小化提示），再按会话组装结果（动作后只列出变化的元素、按需附带截图）
    desktop.go               get_desktop_state、桌面元素点击、等待用户停手
    trace.go                 UCU_DEBUG=1 时记录各步耗时
    compact.go               合并只含文字的行和单元格、访达的文件行，隐藏无标签的结构层
    pointer.go               scroll、drag、hover，按元素编号、文字或像素坐标确定位置；后台和前台的按压
    gesture.go               按压的路径：直线、类人曲线、抖动、按住
    click.go                 click，以及“辅助功能优先”的点击路由、避开遮挡的点击位置、别的进程画的面板
    web.go                   browser_ 工具（各有自己的参数）：标签页列表、打开、读取、点击、填写、滚动、跳转、关闭；每次操作标签页前的共同检查（暂停、标签页编号、所在网站的授权）；网页上的光标
    webpress.go              网页里的拖动和长按：扩展在网页里合成事件，或临时显示标签页后经 Chrome 窗口发后台事件、用真实鼠标
    webpage.go               读取网页：调用扩展的快照，页面跳到别的网站时重新检查授权；把结果写成给智能体的文字
    webgroup.go              智能体开的标签页所在的标签组：组名、按光标颜色选的分组颜色、每个会话的组编号和它开过的标签页；会话结束时关掉这些标签页
    session.go               会话结束：光标退场，清掉该会话的比较记录、客户端、使用说明记录和用户的决定，关掉它开的、还在组里的标签页
    webconfirm.go            网页上的点击和填写：危险操作和支付页面的确认，与桌面工具同一套判断
    website.go               网站：授权的单位，请求和查询授权
    text.go                  type_text、press_key、set_value，兼顾输入法的文字输入
    field.go                 字进哪个框：指定的窗口接收按键，指定的框有焦点才打；密码框的写入和结果判断
    system.go                list_apps（带窗口数目）、list_windows（不指定应用时只给所有窗口的标题）、open_app、perform_action、invoke_menu、get_app_state 参数、manage_window
    verify.go                动作前后对比：元素树、截图局部像素、打开或关闭的窗口
    focus.go                 会打开菜单的操作：授权检查、等待用户停手、20 秒自动关闭；后台动作后的焦点保护，前台操作开始时作废
    forget.go                窗口关掉或应用退出后，清掉它的元素登记表和各会话的比较记录（最多每 30 秒查一次）
    foreground.go            前台兜底：调到前台、确认拿到键盘和点击位置、真实输入、恢复现场
    browser.go               open_url：地址栏写入、新标签页按钮、启动浏览器后归还焦点
    gate.go                  调用前检查：确定要操作的应用并请求授权；危险操作和支付页面的确认
    handoff.go               ask_user：把一步交给用户，等待期间不占用该应用，别的调用照常进行
    record.go                录制（动作、目标元素描述、截图）；回放时重新定位并改写参数，密码框的一步交给用户
    hints.go                 各类应用的使用说明，每个会话第一次读取该应用时附上
    find.go                  find、wait_for，以及按文字指定元素（target）
    batch.go                 batch：一次调用执行多步
    beside.go                用户和智能体在同一浏览器的两个窗口里时，哪些能在后台做，哪些要等用户停手
    pick.go                  网页的下拉框和日期框：按键选、填，再核对
    zoom.go                  截图局部放大；标注截图用的元素框
    keys.go                  按键组合解析（随键盘布局变化）
    coords.go                截图像素与屏幕坐标换算、截图尺寸规则
  platform/                  cgo + Objective-C，只做系统调用
    types.go                 类型：元素、快照、应用、窗口、显示器、按键、系统弹窗等
    names.go                 程序的别名（微信、WeChat、Weixin 是同一个）；先用应用自带的各语言名字
    words_darwin.go          给智能体和用户看的文字里系统自己的词：系统名、菜单栏、访达、快捷键
    handlers.go              界面回调（面板选项、暂停快捷键、网页输入）的登记与分发
    putback.go / tug.go      应用自己跑到前面被放回的次数；反复回到前面的不再放回
    datadir_darwin.go        UCU 的数据目录（在应用支持文件夹）
    keys_darwin.go           键名到键码、回车等常用键、快捷键用的修饰键、是否按键输入文字
    bridge.h                 Go 调用的 C 接口，按定义所在的文件分组，写明返回值约定
    util.h                   Objective-C 共用的辅助函数：释放池、JSON 读写、PNG 编解码、等待异步结果、主线程执行、前台事件的标记
    skylight.h               运行时取用的系统私有调用（SkyLight、进程管理），以及发给进程的事件记录的字节布局
    app.m / app.go           NSApplication 和应用委托（重新打开时显示窗口）、权限、应用、窗口、显示器、后台启动、打开网址、前台进程、某点处的窗口列表和系统命中测试、应用是否基于 Chromium
    hit.go                   点击某点会落到哪个窗口、哪个应用：按窗口列表从前往后找，只越过本程序的、全透明的和程序坞、通知中心那种与显示器一样大的叠层；系统弹窗的真实输入和前台模式共用这一条规则
    capture.m / capture.go   单窗口截图：WindowServer 直接读取窗口内容，ScreenCaptureKit 兜底
    ax_internal.h            辅助功能的内部声明
    ax_registry.m            元素登记（编号稳定）、每个应用一把锁、各进程网页辅助功能的开启状态
    ax_window.m              窗口的辅助功能元素（含其他桌面空间、套在大窗口里的提示框）、输入该发往的窗口、窗口管理
    ax_attr.m                属性读取与转换：位置大小、标签、值、动作名，快照和单个元素共用的节点格式
    ax.m / ax.go             按编号或坐标取元素、命中测试、聚焦元素、动作、写值、聚焦、插入文字、拼接写值
    desktop.m / desktop.go   菜单栏状态图标、程序坞、前台应用菜单；整块显示器截图
    ocr.m / ocr.go           Vision 文字识别（中英文）
    annotate.m / .go         在截图上画元素框和编号（CoreText）
    ax_tree.m                窗口的辅助功能树快照（裁剪、等待网页树就绪、打开的菜单、范围与概览）
    ax_menu.m                按路径执行菜单项、列出菜单，不打开菜单；原生下拉框按名字选一项
    focus_darwin.go          让某个元素得到键盘焦点而不把应用带到前面（后台点击、Tab），写网页输入框之前先取得焦点
    input.m / input.go       经 SkyLight 路由的鼠标、滚动、按压（拖动和长按）；按进程发送的键盘事件
    keymap.m                 当前键盘布局可输入的字符；检测是否启用了输入法
    quiet.m / quiet.go       名单里的应用一律不经辅助功能访问：判断进程是否在名单里
    foreground.m / .go       激活应用（含后备做法）、当前键盘所属进程、真实鼠标和键盘事件（带标记）
    pasteboard.m             前台粘贴用的剪贴板暂存与恢复，放上到恢复之间别的粘贴排队等候
    sysdialog.m / .go        系统弹窗的读取和操作
    keychain.m / .go         “始终允许”用的钥匙串条目（读写都不弹框）
    panel.m                  不抢焦点的提示横幅（授权、倒计时确认、支付页面、交给用户）：右上角、玻璃材质、系统按钮，次要选项收在“更多”里
    window.m                 UCU 窗口（半透明单页分组表单，顶部渐进模糊）：状态和暂停、正在操作、权限（首次启动依次请求）、控制（暂停快捷键、危险操作确认、操作记录）、应用和网站名单（见 approvals.m）、自动填入密码的规则、接入智能体；显示的内容变了才重画，下拉菜单打开时不重画
    approvals.m              窗口里的应用和网站名单：标题下居中的切换按钮分开应用和网站；应用的 + 选一个应用禁止，网站的 + 在列表下面出现输入框，输入网址或域名后允许（填错时输入框晃动、边框变红，内容保留；已有的直接选中）；− 移除选中的一项；“允许所有网站”开关（打开前用系统确认框提示风险）；网站可改成整个主域名（下拉菜单里，或鼠标移到这一行时出现的按钮）；“管理”状态下勾选多项一起删除
    window_internal.h        窗口控制器的声明，window.m 和 approvals.m 共用
    form.h / form.m          窗口分组表单的部件：圆角分组、行（图标、标题、说明、行尾控件）、单色符号、“已允许”状态
    permissions.m            窗口列出的三项权限：是否已授权、首次弹系统框、之后打开系统设置
    harness_icon.m           接入的智能体（Claude Code、Codex、Antigravity、Pi）的单色标志，按矢量路径绘制
    popover.m                点菜单栏图标弹出的面板，写法同系统的 Wi‑Fi 菜单：UCU 加开关（关掉即暂停）、正在操作的应用、新版本和“立即更新”、打开 UCU、退出；设置都在窗口里
    uikit.h / uikit.m        原生界面的公共部分：系统按钮（第一下就能点）、玻璃材质、按中文词断行的文字、单色符号、应用图标、浮动面板、从上往下排的视图
    ui_state.h / ui_state.m  主程序推来的状态（控制层的状态结构）在原生侧唯一的读取处，和回传给主程序的动作名
    ui_internal.h            菜单栏、面板、窗口之间互调的函数
    status.m                 菜单栏图标（有新版本时右上角带小圆点）、暂停快捷键的按键监听（其他应用里和 UCU 自己的窗口里）
    control.go / callbacks.go  提示横幅、菜单栏、锁屏和输入监控的 Go 接口；面板选项和快捷键回调
    overlay_internal.h       光标的内部声明
    overlay.m / overlay.go   光标的窗口、窗口所在的桌面空间、帧循环（显示器刷新信号加慢速定时器）、会话颜色（取自壁纸）、C 入口
    cursor.m                 单个会话的光标：跟着光标走的小窗口、排在目标窗口上方并进入它的空间、淡入淡出、点击波纹、跟着按压的路径走
    cursor_motion.m          光标的运动：弧线、弹簧、飞行时转头、雾的拖尾、静止时的转头、按住时缩小，不涉及绘制
    cursor_art.m             光标的绘制（箭头、白边、蓝色的雾和亮处的压暗层、波纹），实时显示和离屏预览共用
    admin_darwin.go          以管理员身份运行的程序：Mac 上没有这一类
test/e2e/                    端到端测试（构建标签 e2e）
  harness_test.go            测试框架：编译测试程序（按内容缓存在用户缓存目录的 ucu-e2e-fixtures，每次运行复制一份）、启动应用、调用 ucu、检查是否打扰用户；每个测试结束时关掉它打开的应用，整套测试结束、到时限或被外部结束时结束本次启动的全部进程，撤销对系统的改动
  relay_test.go              接入协议的测试客户端：读事件、发回答，等待都有期限
  mcp_test.go                MCP 的测试客户端，随测试结束
  devtools_test.go           经 Chrome 开发者工具的管道，在无界面浏览器里替用户做手动操作（拖出组、关标签页、查窗口）
  extension_test.go          浏览器扩展：无界面浏览器里的开页、标签组、点出来的新页、会话结束时关页、网页里的拖动和长按；有界面的网页光标（需 UCU_E2E_FOCUS=1）
  e2e_test.go                AppKit、SwiftUI、Chrome、Electron、WebKit、MCP 各项测试
  typing_test.go             打字进哪个框：登录页、原生密码框、同一应用的两个窗口，开着和没开输入法各一遍；真实 Chrome 的登录页（需 UCU_E2E_FOCUS=1）
  find_test.go               find、wait_for、batch、按文字指定、list_menus、zoom、annotate
  actions_test.go            动作结果核对、菜单授权、前台兜底、浏览器（转移焦点的部分需 UCU_E2E_FOCUS=1）
  control_test.go            应用授权、倒计时确认、交给用户、暂停（暂停快捷键的测试需 UCU_E2E_FOCUS=1）
  system_dialog_test.go      系统弹窗：替身密码框、宿主密码框、跨桌面；真实系统框需 UCU_E2E_FOCUS=1
  drag_test.go               拖动和长按：后台的滑块、选中文字、画板、长按手势；系统拖放、前台真实鼠标、网页的窗口和前台方式（需 UCU_E2E_FOCUS=1）
  space_test.go              用户看不见的桌面上的窗口和面板：后台点击、按键、默认选中的窗口
  perception_test.go         概览与展开、文字识别、最小化窗口、桌面状态
  visual_test.go             录制光标运动并生成逐帧拼图（UCU_E2E_RECORD=1 时运行）
  fixtures/                  测试程序（AppKit、SwiftUI、WebKit、网页、Electron）、监视进程、点击面板按钮和按 Esc 的辅助程序；window.swift 是它们共用的建窗口代码
  setup.sh                   下载 Chrome for Testing 和 Electron 到 .cache
test/visual/
  cursor_preview.m           离屏渲染光标的外观和运动（make cursor-preview）
  window_preview.m           用假数据离屏画出整个 UCU 窗口，中英文、深浅色各一张（make window-preview，输出到 bin/window-preview，要有一块比窗口高的屏幕）；首页的窗口图也由它画（make readme-window，输出到 docs/images），官网的深色窗口图用 make site-window（输出到 bin/site-window）
  window_still.swift         把窗口连同底板合成截图，玻璃材质才有真实的样子
  frames.swift               把录屏拆成逐帧拼图
docs/reference.md            参考（英文；中文在 reference.zh-CN.md）：接入、命令行、工具、设置、浏览器扩展、已知限制
docs/how-it-works.md         工作原理（英文；中文在 how-it-works.zh-CN.md）：架构和各项做法
docs/images/                 首页用的图：开头的横幅、截图（中英两套）、系统框示意、录屏
docs/design.md               每项做法的来源与取舍
docs/requests.md             把等用户处理的事告诉别的程序：接口与现状
docs/apps.md                 各类应用的使用说明与实测记录
docs/localization.md         界面语言：怎么做的、怎样加一种语言
packaging/Info.plist         UCU.app 的信息文件（无程序坞图标的代理应用，开发语言为英文）
packaging/l10n/              界面译文，一种语言一个 <语言>.lproj/Localizable.strings；英文是代码里的原文，en.lproj 为空表
packaging/AppIcon.icns       应用图标（make icon 生成）
packaging/make_icon.m        绘制应用图标和浏览器扩展图标：深色圆角方形、蓝色的雾、与虚拟光标相同的箭头
scripts/sign.sh              用团队的开发证书签名 UCU.app（加固运行时）；没有证书时临时签名
scripts/devid.sh             把签好的 UCU.app 经 Xcode 归档导出，换成开发者身份签名（苹果联网代签）；make install 和发布共用
scripts/identity.sh          给脚本读取身份设置
scripts/release.sh           发布：开发者身份签名、苹果公证、生成 dist/UCU.zip 和 dist/UCU.dmg，可上传到 GitHub 发布页
scripts/check-public.sh      推送前检查：提交的作者、说明、改动和文件里有个人信息就拒绝推送；也检查发布的程序
LICENSE                      MIT 许可证
CONTRIBUTING.md              参与开发的说明（英文；CONTRIBUTING.zh-CN.md 是中文）
docs/release.md              身份、签名、发布、发布说明的格式、推送前检查和给 OrZen 的安装约定
docs/updates.md              自动更新：检查、校验、替换、重启、扩展重新加载，怎么验证
CHANGELOG.md                 各版本的发布说明（英文在前、中文在后），发版脚本从这里取
```

## 浏览器扩展（integrations/chrome）

| 文件 | 职责 |
|---|---|
| `manifest.json` | 权限声明；名称和说明取自 `_locales`；`key` 在编译时（`make extension`，生成到 `bin/chrome-extension`）换成身份设置里的扩展公钥，它决定扩展编号；`version` 同时换成 `internal/version` 里的版本号 |
| `background.js` | 连接本机通信程序（名字在编译时换成身份设置里的浏览器通信名），执行标签页命令；执行前确认标签页仍在已授权的网站上；把元素位置换算成屏幕坐标；为窗口方式的按压临时显示标签页再换回；点击和填写期间网页打开的新标签页留在后台、放进智能体的组，并报给智能体 |
| `_locales/<语言>/messages.json` | 扩展说明的译文（英文和简体中文，默认英文） |
| `icon16/32/48/128.png` | 扩展图标，与应用图标相同（make icon 生成） |
| `groups.js` | 标签组：把智能体开的标签页放进它会话的组（组编号由守护进程记住并随命令传来，扩展重载后仍进同一组）；会话结束时关掉它开的、还在组里的标签页，组里其余的移出组，要关的是窗口最后的标签页时先留一个新标签页；建组和关闭排在同一个队列里 |
| `page.js` | 注入网页执行的函数：把页面读成带编号的文字（编号在元素存在期间不变，可只返回变化的行），按编号点击和填写（点的是在新标签页打开的链接或表单时，不让网页自己开，把地址交给扩展），滚动，元素在网页里的位置（给光标用），按路径合成指针、鼠标和拖放事件（拖动和长按） |
