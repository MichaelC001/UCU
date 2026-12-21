# 目录与文件职责

```
cmd/ucu/main.go              命令行入口：mcp、call、script、tools、doctor、setup、extension、record、replay、log、pause、resume、stop、daemon
cmd/ucu/requests.go          ucu requests：把等用户处理的事告诉接入的程序（不写进帮助，不给智能体看）
cmd/ucu/replay.go            record 与 replay：开始和结束录制，按角色和标签重新定位后回放
cmd/ucu/replaced.go          Windows 覆盖安装留下的旧程序文件清理（校验安装目录与文件前缀）
cmd/ucu/system_*.go          命令行里两个系统不同的部分：是不是从图标打开的、权限相关的帮助和 ucu setup、ucu extension 显示扩展文件夹和加载步骤
internal/
  version/version.go         版本号，以及用来识别守护进程的“程序身份”
  identity/                  UCU 的身份：包标识、浏览器通信名、扩展公钥、命令名（见 docs/release.md）
    identity.env             包标识（也是数据目录名和钥匙串条目前缀）、浏览器通信名、扩展公钥、命令和接入名、团队编号、发布地址；Makefile 和脚本也读它
    identity.go              编译时嵌入 identity.env，扩展编号由公钥算出
  daemon/
    daemon.go                守护进程：unix socket、单实例锁、空闲退出、AppKit 主循环；一条连接上的工具调用并行执行，按请求编号回复；连接断开或客户端取消某次调用时，这次调用不再等用户；工具内部出错只让该次调用失败；各种退出方式共用一个收尾
    conn.go                  客户端连接上的请求分派、流式通知与取消处理
    front_darwin.go          Mac 守护进程前台窗口变化通知（无操作占位）
    client.go                客户端：连接、按身份替换旧守护进程（自己的程序文件已被更新换掉时不替换）、自动启动；多个调用共用一条连接，各自按编号等回复；不等了就告诉守护进程取消
    update.go                自动更新的时机：每小时看一次是否该检查，空闲时或“立即更新”时安装，交给新版本并确认它接手，失败时拿回锁和通信文件
    proc_darwin.go / proc_windows.go  单实例锁、日志重定向、启动守护进程（Mac 经 LaunchServices，Windows 用 UCU.exe；从打包的程序里启动时以资源管理器为父进程）、本程序是不是在打包的程序里运行、取本地连接对端的进程号
    permissions_*.go         ucu doctor 里的权限和 ucu setup；Windows 不需要权限
  update/                    自动更新（见 docs/updates.md）
    update.go                更新源、每天一次的检查、下载（核对大小和摘要）、版本比较
    verify.go                校验下载的程序：包标识、版本号、团队的开发者身份签名、公证
    install.go               复制到 UCU.app 旁边，原子对换；新版不接手时换回
    install_windows.go       Windows 上还不安装更新
  mcp/server.go              MCP stdio 服务（JSON-RPC），把调用转发给守护进程；智能体取消调用时转告守护进程，不再回复
  mcp/instructions_*.go      Mac 与 Windows 各自的 MCP 服务器使用提示
  l10n/                      界面文字的翻译：按 UCU 或系统的语言读 Localizable.strings，Go 和原生界面共用（见 docs/localization.md）
    l10n.go                  查译文、带参数的文字
    l10n_darwin.go           Mac：从 UCU.app 的资源里读
    l10n_windows.go          Windows：按系统界面语言读 UCU.exe 旁边 l10n 文件夹里的译文
    strings.go               解析 .strings 格式
  journal/journal.go         动作日志：每次调用一行 JSON，文字只记长度（批量调用的各步也一样），网址去掉查询参数；按文件位置跟随新记录
  journal/oldkeys.go         升级后第一次启动时，去掉旧日志和录制里打字的按键
  browser/                   浏览器扩展的连接
    hub.go                   守护进程一侧：保存扩展的连接，发送标签页命令并等待回复
    browsers.go              多浏览器与多用户资料的连接管理、名称去重与最近使用排序
    commands.go              扩展的每条命令各自的参数和返回结构（字段名与 background.js 一致）
    host.go                  本机通信程序（由 Chrome 启动，在扩展和守护进程之间中转，握手报文由命令入口用守护进程的请求结构生成）；扩展文件的落地
    register_darwin.go       Mac：清单写进 Chrome 的文件夹，浏览器进程号取父进程，随 UCU.app 带的扩展
    register_windows.go      Windows：清单写进数据目录，在注册表里给 Chrome 和 Edge 各登记一份；浏览器进程号从 Chrome 传来的窗口句柄取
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
    sysauth_darwin.go / sysauth_other.go  从 Mac 的实时认证日志辨别系统密码框是验证通过、被拒还是被用户取消
    sysanswer.go             执行接入方的答复：按按钮、填密码、看框是否接受
    hosted.go                系统设置里没有界面元素的密码框：从截图识别、重读、真实键盘填写
    rules.go                 始终允许的规则和共用的密码：钥匙串存取、自动填入
    codex_*.go               Windows 上巡检并同步停用 Codex 桌面版自带电脑操作（Mac 为空实现）
  agents/agents.go           在窗口里一键接入 Claude Code（MCP）、Codex（config.toml）、Antigravity（mcp_config.json）、pi（mcp.json）
  agents/codex_*.go          Codex 配置解析与状态判断（codex_settings.go）、TOML 局部编辑（codex_edit.go）、默认允许规则（codex_approval.go）、托管记录与恢复（codex_managed.go）、Mac 与 Windows 接入入口（codex_darwin.go / codex_windows.go）
  agents/find_*.go           两个系统上 Claude Code、Codex 装在哪里、接入时写哪个 ucu 命令
  agents/places.go           同一个智能体装在几处（Windows 和 WSL 里的各个 Linux）时，全部接上才算已接入；正在接入的状态
  agents/wsl.go              WSL 里的智能体：在 Linux 里用用户自己的身份读写设置的脚本，以及和 Windows 共用 Codex 文件夹时的写法
  agents/wsl_windows.go      列出 WSL 里的 Linux、在里面运行脚本；没在运行的不启动，用上次看到的结果（数据目录的 wsl.json）
  fileutil/fileutil.go       整文件写入（写到一半失败时原文件不变）
  fileutil/app_*.go          程序所在的 UCU.app 或安装文件夹；Windows 上窗口程序和命令行是两个文件，各在哪里
  script/                    在单独的进程里运行一段 JavaScript 程序，与操作应用无关
    api.js                   程序能用的函数，都变成发给守护进程的请求
    worker.go                子进程：运行程序，内存和计算时间的上限
    run.go                   守护进程一侧：启动子进程、回答请求、到时限或取消时结束它
    protocol.go              两边的消息和限额
    rejections.go            找出没人等待的异步错误和它的行号
    process_*.go             脚本子进程的平台进程隔离与结束处理
  engine/                    工具逻辑，与具体系统接口无关的部分
    engine.go                调用入口（每次调用带着智能体是否还在等）、每个应用轮流执行、让步于用户、光标调用、动作前的准备；会察觉电脑操作的应用名单（只用截图和事件操作）
    target.go                应用和窗口解析：按名称、包标识或进程号找应用，按编号或标题找窗口，没有窗口时请应用打开一个
    tools.go                 工具目录：名称、描述、参数结构；每个工具怎样过用户的控制、是否不占应用地等待、是否录制、回放时是否重新定位、写进应用的是哪个参数
    guides.go                按需读取的指南文档（MCP resources 与 run_script help("examples") 共用）
    nudge.go                 按会话统计连续单步动作并在适当时提醒改用 run_script 或 batch
    docedit.go               Mac 原生文稿写入后净零按键标记已修改、单行绑定输入框走编辑管线提交
    state.go                 元素列表格式化、变化摘要
    snapshot.go              状态选项；先读取窗口（元素树、截图、文字识别、其他窗口、最小化提示），再按会话组装结果（动作后只列出变化的元素、按需附带截图）
    desktop.go               get_desktop_state、桌面元素点击、等待用户停手
    trace.go                 UCU_DEBUG=1 时记录各步耗时
    compact.go               合并只含文字的行和单元格、访达的文件行，隐藏无标签的结构层
    pointer.go               scroll、drag、hover，按元素编号、文字或像素坐标确定位置；后台和前台的按压
    gesture.go               按压的路径：直线、类人曲线、抖动、按住
    click.go                 click，以及“辅助功能优先”的点击路由、避开遮挡的点击位置、别的进程画的面板
    web.go                   browser_ 工具（各有自己的参数，支持 tab_id 或按标题/网址关键词直达 tab）：标签页列表、打开、读取、页内查找（browser_find）、点击、填写、滚动、跳转、关闭；每次操作标签页前的共同检查（暂停、标签页编号、所在网站的授权）；网页上的光标
    webpress.go              网页里的拖动和长按：扩展在网页里合成事件，或临时显示标签页后经 Chrome 窗口发后台事件、用真实鼠标
    webpage.go               读取网页：调用扩展的快照，页面跳到别的网站时重新检查授权；把结果写成给智能体的文字
    webgroup.go              智能体开的标签页所在的标签组：组名、按光标颜色选的分组颜色、每个会话的组编号和它开过的标签页；会话结束时关掉这些标签页
    webtabs.go               标签页列表（按用户最近使用的时间排序、未授权的给标题）、打开网址（已经开着的原样返回）、在窗口里显示标签页并换回
    webdialog.go             网页的对话框：命令没有答复时在窗口里寻找、读出和回答
    webdialogfind.go         在浏览器窗口与元素树里定位原生网页对话框、判断网页是否卡住
    session.go               会话结束：光标退场，清掉该会话的比较记录、客户端、使用说明记录和用户的决定，关掉它开的、还在组里的标签页
    webconfirm.go            网页上的点击和填写：危险操作和支付页面的确认，与桌面工具同一套判断
    website.go               网站：授权的单位，请求和查询授权
    text.go                  type_text 以及兼顾输入法的文字输入与回读核对
    keys.go                  按键组合解析（随键盘布局变化）与 press_key 执行和核对
    setvalue.go              set_value 直接写值、下拉选值与回读核对
    field.go                 字进哪个框：指定的窗口接收按键，指定的框有焦点才打；密码框的写入和结果判断
    input.go                 每次发送前统一检查授权、暂停、窗口、输入框、按键和指针位置
    pressguard.go            连续切换焦点后判断按键是否需要询问，保护密码框中的按键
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
    program.go               run_script：运行智能体写的程序，限额、终止的原因、最后的报告
    program_ops.go           程序的每种请求怎样变成普通的工具调用；填写、选择、勾选后读回核对
    spot.go                  按下前核对元素还在那个位置；列表移动了就等它停住，按新位置再按
    program_aim.go           程序按原文或正则表达式寻找元素，辨别列表是否完整和稳定，找不到时提示相近文字
    program_web.go           程序里网页的定位、等待稳定、元素与行列表读取
    program_web_ops.go       程序里网页操作分派（点击、填写、勾选、拖动、切标签、收尾读取）
    program_record.go        程序保存过的元素还在不在原来那一行
    program_items.go         Windows 的列表怎样读成行和单元格；同一个文件的条目和名称列只算一个
    program_help.go          run_script 的工具说明，和程序里 help() 给出的用法
    beside.go                用户和智能体在同一浏览器的两个窗口里时，哪些能在后台做，哪些要等用户停手
    pick.go                  网页的下拉框和日期框：按键选、填，再核对
    desk / explorer / form / program / chrome / code_windows_test.go  在 Windows 上自己开窗口跑的测试：资源管理器、老式 .NET 窗口、一次写一小段程序、Chrome 的两个窗口、VS Code（见 docs/windows.md）
    zoom.go                  截图局部放大；标注截图用的元素框
    imagefmt.go              返回给智能体的截图格式（PNG / 有损 JPEG / auto 自动压缩，本机 OCR 与像素对比仍用原图）
    coords.go                截图像素与屏幕坐标换算、截图尺寸规则
  platform/                  只做系统调用，Mac 和 Windows 各一份，函数和类型相同（见 docs/windows.md）
    types.go                 两个系统共用的类型：元素、快照、应用、窗口、显示器、按键、系统弹窗等
    names.go                 程序的别名（微信、WeChat、Weixin 是同一个），两个系统共用；Mac 上先用应用自带的各语言名字，Windows 上先用开始菜单里的名字
    words_*.go               给智能体和用户看的文字里两个系统不同的词：系统名、菜单栏或通知区域、访达或文件资源管理器、快捷键
    handlers.go              界面回调（面板选项、暂停快捷键、网页输入）的登记与分发
    titles.go                窗口标题写的是不是这个文件：打开文件后靠它确认，免得读到用户别的内容
    putback.go / tug.go      应用自己跑到前面被放回的次数；反复回到前面的不再放回
    renumber.go              每次读取都换编号的行，保留原来的编号
    grid.go                  截图上的像素网格绘制辅助
    insertion.go             按选区前后文拼接写入值的纯逻辑
    switching.go             判断两次前台窗口切换是否属于用户主动切走
    taskbar_color.go         从任务栏图标像素判断按钮是否处于点亮状态
    addresses_test.go        检查 Windows 源码里把地址交给系统的写法（写错会丢结果或崩溃）
    datadir_darwin.go / datadir_windows.go  UCU 的数据目录（Mac 在应用支持文件夹，Windows 在用户目录的 .ucu）
    keys_darwin.go / keys_windows.go  键名到键码、回车等常用键、快捷键用的修饰键、是否按键输入文字
    —— Mac（cgo + Objective-C）——
    cgo.go                   cgo 编译标志与链接框架声明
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
    permission_guide.m       首次缺权限时贴靠在“系统设置”下方的浮动液态玻璃引导小窗（30 Hz 跟随、1 Hz 自动步进）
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
    —— Windows（纯 Go，不用 cgo）——
    page_windows.go          Chromium 网页在后台的点击和键盘：默认操作、把键盘交回网页、用户是不是在同一浏览器的另一个窗口
    covered_windows.go       窗口被完全盖住时让 Chromium 继续显示网页
    front_windows.go         后台操作期间守住用户的前台窗口，屏蔽同进程隐藏 Chromium 辅助窗，放回跑到前面的应用
    document_windows.go      打开文件和文件夹：由哪个应用打开、没有关联程序时交给用户、关掉“选择一个应用”
    identity_windows.go      授权记的是哪个程序：商店应用按包，其余看签名和程序所在的位置
    flash_windows.go         熄掉 UCU 自己的输入点亮的任务栏图标
    taskbar_windows.go       从屏幕上看哪些任务栏按钮亮着（有新消息）
    quiet_windows.go         名单里的程序一律不发界面读取请求
    admin_darwin.go / admin_windows.go  以管理员身份运行的程序、正在等用户回答的管理员确认框
    win32_windows.go         系统函数表、窗口句柄的常用查询、枚举窗口、等目标处理完消息
    sysdialog_windows.go     系统凭据框（“Windows 安全中心”）的读取、填密码和按按钮
    annotate_windows.go      在截图上画元素框和编号
    com_windows.go           COM 调用、BSTR、VARIANT、SAFEARRAY
    uia_windows.go           UI Automation：缓存整棵子树一次读完、属性、调用和切换等模式、写值、选区、滚动
    composing_windows.go     用户是否正打着没上屏的字；Chromium 报告的旧词不算
    keybox_windows.go        按键之前核对焦点：不进藏起来的标签页，没有焦点时给窗口的主文本框
    caret_windows.go         文字里的选区和光标：读出来、写完文字后放到刚写的字后面
    ax_windows.go            元素树快照（控件类型映射成 Mac 的角色名，编号按运行时标识稳定）、命中测试、单元素重读与登记清理
    tooltip_windows.go       Windows 同线程独立悬浮提示小窗读取（100ms 超时）与去重并入元素列表
    ax_edit_windows.go       Windows 元素的动作执行、选区切换、写值、插入文字与后台聚焦
    emoji_windows.go         Qt/微信后台输入表情时的焦点队列修复
    explorer_windows.go      Windows 资源管理器标签页路径、列表选区与剪贴板辅助
    app_windows.go           按显示器缩放、应用和窗口列表（任务切换器的规则）、显示器、空闲时间
    desktops_windows.go      窗口是不是开在别的虚拟桌面上（和挂起的商店应用一样被系统隐去，要问外壳才分得开）
    choice_windows.go        程序用的下拉框选择、按住 Shift 选一段、滑块写数字
    items.go                 认出以类型名代替名称的列表条目（WPF）
    launch_windows.go        找程序、后台启动、打开网址、默认浏览器
    startmenu_windows.go     开始菜单里的应用：显示的名字、入口、程序
    capture_windows.go       窗口截图（先取系统合成的画面，不行再用 PrintWindow，全黑时改用屏幕复制）、整块显示器截图
    wgc_windows.go           系统的窗口捕获（Windows.Graphics.Capture）：Direct3D 设备、无边框的一次性捕获、读回像素
    menu_windows.go          菜单：传统菜单栏直接读和发命令，应用自己画的菜单经 UI Automation 逐级展开后点选
    ocr_windows.go           文字识别（Windows.Media.Ocr），等待系统异步操作、读系统字符串和列表
    input_windows.go         后台键盘输入与文字发送：投递按键和字符消息到目标焦点窗口
    pointer_windows.go       后台鼠标点击、滚动与按压拖动：投递指针消息给最深的子窗口并统一处理支持的修饰键
    foreground_windows.go    前台兜底：调到前台、真实鼠标和键盘（带标记，文字按字符发送，不经键盘布局和输入法）、某点处的窗口、调用方的进程链
    window_windows.go        窗口管理：最小化、移动、调整大小、关闭，都不激活
    keychain_windows.go      凭据管理器存取
    overlay_windows.go       光标：每个会话一个分层小窗口（鼠标穿透、不激活），排在目标窗口正上方；独立线程的帧循环（跟随系统合成的节奏，没有光标显示时停下）；会话颜色取自壁纸；UCU 自己复制屏幕时把光标排除在外
    cursor_motion_windows.go 光标的运动：cursor_motion.m 的 Go 版，常数和弹簧相同，长度按显示器缩放换算
    cursor_art_windows.go    光标的绘制：cursor_art.m 的形状和颜色，用 Go 逐像素画成分层窗口要的预乘 BGRA；窗口看不到下面的内容，雾改用固定的浅色压暗
    control_windows.go       还没做的部分（剪贴板、系统弹窗）的占位；锁屏检查
    desktop_windows.go       任务栏和托盘（含打开着的隐藏图标溢出区）里能按的元素，get_desktop_state 用
    hotkey_windows.go        暂停快捷键：低级键盘钩子看所有应用里按的键（连按 Esc，或 Ctrl+Alt+Win+P），按键照常放行，UCU 自己发的键跳过
    ui_windows.go            界面（MyGo）：主线程的事件循环、守护进程推来的状态、托盘图标和它的弹出面板（popover.m 的布局）
    ui_banner_windows.go     授权横幅（panel.m）：不抢焦点，在指针所在显示器右下角向上叠放，倒计时、“更多”按钮
    ui_window_windows.go     UCU 主窗口（window.m、form.m）：分组设置页，各部分只在显示的内容变了时重画
    ui_approvals_windows.go  主窗口里的应用和网站两张列表（approvals.m）：管理模式、整个域名、允许所有网站、手动添加网站
    ui_art_windows.go        界面的图：托盘图标、程序的图标、代替 SF Symbols 的系统图标字体
    ui_marks_windows.go      接入智能体一栏里各家的标志（harness_icon.m 的路径）
    ucu_icon.png             UCU 的图标，横幅角标和主窗口用；是 integrations/chrome/icon128.png 的副本
test/bench/                  速度基准测试：bench_form.swift（原生表单测试应用）、mcp_spy.py（记录真实智能体每次调用耗时与字数）、run.py（UCU 自身耗时与真实智能体五项任务端到端测速及前后对比，见 docs/web-tests.md）
test/e2e/                    端到端测试（构建标签 e2e）
test/pages/                  虚构的网页（报名表、订单列表、嵌入别的网站、对话框、遮挡），记下真正做成了什么；端到端测试用，也可以单独运行（go run ./test/pages 结果文件）给真实的智能体用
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
  document_test.go           Mac 原生文稿写入标“已修改”与单行绑定输入框提交核对
  hover_test.go              Mac 后台辅助功能悬停展开与自动收起核对
  popup_test.go              Mac 被遮挡原生下拉框静默选值与独立弹框归属主窗口反查
  sentinel_test.go           8 项零打扰哨兵与隔离双人共用并发打字测试
  fixtures/                  测试程序（AppKit、SwiftUI、WebKit、网页、Electron、文稿、悬停、弹框）、8 项零打扰监视进程、点击面板按钮和按 Esc 的辅助程序；window.swift 是它们共用的建窗口代码
  setup.sh                   下载 Chrome for Testing 和 Electron 到 .cache
test/windows/front.ps1       Windows 实测用：输出前台窗口、鼠标位置、剪贴板序号、按着的修饰键和空闲秒数，测试前后各记一次
test/windows/fgwatch.ps1     Windows 实测用：每 2 毫秒监测前台切换、鼠标偏移、剪贴板序号、Z 序抬起与前台应用意外弹窗（不记标题）
test/windows/sandbox/        Windows Sandbox 无人值守隔离跑测脚本（生成 .wsb 配置、沙盒内启哨兵跑全部测试并汇总输出）
test/windows/credprobe.ps1   Windows 实测用：打开系统的凭据框（内容虚构），查别的程序能看到什么、能不能填密码框和按取消，最后自己关掉；带 -Wait 时不动它，等接入方代答后打印收到的内容；会到前台，用户离开时才跑
test/windows/region.ps1      Windows 实测用：按进程名或标题把一个测试窗口所在的屏幕区域存成 PNG（含光标），只用于内容是虚构的窗口
test/windows/fixture/        Windows 实测用的经典窗口（菜单栏、输入框、按钮、长列表），收到的每个操作写进 %TEMP%\ucu-<程序名>.jsonl；make windows-test 编译
test/windows/packaged/       Windows 实测用：让自己在一个打包的程序（商店应用，默认记事本）里运行，核对从那里启动和连接 UCU 的结果和外面一样；make windows-test 编译
test/windows/scaledwindow/    自动测试用的窗口：按指定的高分屏支持方式显示标准列表、滑块和自己画的嵌套子窗口，记下收到的鼠标坐标
test/windows/webfixture/     Windows 实测用的网页服务：在系统分配的端口上提供 test/e2e/fixtures/web，网页收到的事件写进 %TEMP%\ucu-web.jsonl；make windows-test 编译
test/visual/
  cursor_preview.m           离屏渲染光标的外观和运动（make cursor-preview）
  window_preview.m           用假数据离屏画出整个 UCU 窗口，中英文、深浅色各一张（make window-preview，输出到 bin/window-preview，要有一块比窗口高的屏幕）；首页的窗口图也由它画（make readme-window，输出到 docs/images），官网的深色窗口图用 make site-window（输出到 bin/site-window）
  guide_preview.m            离屏画出贴靠在模拟“系统设置”窗口下方的液态玻璃权限引导浮窗（make guide-preview）
  window_still.swift         把窗口连同底板合成截图，玻璃材质才有真实的样子
  frames.swift               把录屏拆成逐帧拼图
docs/reference.md            参考（英文；中文在 reference.zh-CN.md）：接入、命令行、工具、设置、浏览器扩展、已知限制
docs/how-it-works.md         工作原理（英文；中文在 how-it-works.zh-CN.md）：架构和各项做法
docs/windows.md              Windows 版：和 Mac 的不同、各部分的做法、实测得到的系统行为、编译与测试
docs/images/                 首页用的图：开头的横幅、截图（中英两套）、系统框示意、录屏
docs/design.md               每项做法的来源与取舍
docs/requests.md             把等用户处理的事告诉别的程序：接口与现状
docs/apps.md                 各类应用的使用说明与实测记录
docs/localization.md         界面语言：怎么做的、怎样加一种语言
packaging/Info.plist         UCU.app 的信息文件（无程序坞图标的代理应用，开发语言为英文）
packaging/l10n/              界面译文，一种语言一个 <语言>.lproj/Localizable.strings；英文是代码里的原文，en.lproj 为空表
packaging/AppIcon.icns       应用图标（make icon 生成）
packaging/windows/installer.nsi  Windows 安装程序的脚本：装到用户的程序文件夹，开始菜单、系统的应用列表、卸载；make windows-installer 编译
packaging/windows/winres.json  编进 Windows 程序的图标、清单（按显示器缩放）和版本信息
packaging/windows/icon.ico   Windows 图标（make icon 生成，没有 Mac 图标四周的留白）；make_ico.go 把各尺寸合成一个文件
packaging/make_icon.m        绘制应用图标和浏览器扩展图标：深色圆角方形、蓝色的雾、与虚拟光标相同的箭头
scripts/sign.sh              用团队的开发证书签名 UCU.app（加固运行时）；没有证书时临时签名
scripts/devid.sh             把签好的 UCU.app 经 Xcode 归档导出，换成开发者身份签名（苹果联网代签）；make install 和发布共用
scripts/identity.sh          给脚本读取身份设置
scripts/release.sh           发布：开发者身份签名、苹果公证、生成 Mac 的 UCU.zip、UCU.dmg 和 Windows 的 UCU-Setup-amd64.exe，可上传到 GitHub 发布页
scripts/check-public.sh      推送前检查：提交的作者、说明、改动和文件里有个人信息就拒绝推送；也检查发布的程序
scripts/vm-e2e-macos.sh      基于 Tart 虚拟机的 Mac 无人值守隔离端到端跑测脚本（复用本地镜像、TCC 预授权与严格 8 项零打扰哨兵）
LICENSE                      MIT 许可证
CONTRIBUTING.md              参与开发的说明（英文；CONTRIBUTING.zh-CN.md 是中文）
docs/release.md              身份、签名、发布、发布说明的格式、推送前检查和给 OrZen 的安装约定
docs/updates.md              Mac 自动更新：检查、校验、替换、重启、扩展重新加载，怎么验证
docs/web-tests.md            浏览器实测步骤：在假网页上让真实的智能体做哪些事、怎样算通过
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
| `collect.js` | 注入网页执行的读取：列出文字、元素、行和可滚动的区域，嵌入的页面只给出位置 |
| `listing.js` | 把各个页面读到的内容合成一份带编号的文字，和上次相比只给变化 |
| `frames.js` | 嵌入的页面：它们的网站和从属关系、在哪个页面里执行、把各页面读到的内容拼在嵌入的位置上 |
| `numbers.js` | 元素编号：一个标签页里每个号只用一次，用到哪里存在扩展自己的数据库里；也存这份扩展的身份，用来分辨两个浏览器 |
| `dialogs.js` | 命令执行期间记下网页弹出的对话框、得到的回答和设下的定时器，结束后恢复网页原来的函数 |
| `used.js` | 用户最近使用每个标签页的时间，不算智能体自己的切换 |
