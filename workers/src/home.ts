import { illustration } from "./illustration.ts";
import { downloadScript } from "./download.ts";

const repo = "https://github.com/1222hxy/remoteagent";
const source = "https://ra.cocoseek.xyz/dl/";
const windows = source + "RemoteAgent.exe";
const linux = source + "remoteagent";
const commands = [
  ["PowerShell", "Invoke-WebRequest " + windows + " -OutFile RemoteAgent.exe"],
  ["CMD", "curl.exe -fLo RemoteAgent.exe " + windows],
  ["Linux", "curl -fLo remoteagent " + linux + " && chmod +x remoteagent"],
];

const icons = {
  logo: '<rect width="24" height="24" rx="6" fill="#6356ed" stroke="none"/><path d="m6.5 7.5 4.4 4.5-4.4 4.5M13 16.5h5" stroke="white" stroke-width="2.2"/>',
  github: '<path stroke="none" fill="currentColor" d="M12 1a11 11 0 0 0-3.48 21.44c.55.1.75-.24.75-.53v-2.05c-3.07.66-3.71-1.3-3.71-1.3-.5-1.28-1.22-1.62-1.22-1.62-1-.68.08-.67.08-.67 1.1.08 1.68 1.13 1.68 1.13.98 1.69 2.57 1.2 3.2.92.1-.71.38-1.2.7-1.47-2.44-.28-5.01-1.22-5.01-5.44 0-1.2.43-2.18 1.13-2.95-.11-.28-.49-1.4.11-2.91 0 0 .93-.3 3.03 1.12a10.46 10.46 0 0 1 5.52 0c2.1-1.42 3.02-1.12 3.02-1.12.61 1.51.23 2.63.12 2.91a4.26 4.26 0 0 1 1.13 2.95c0 4.23-2.58 5.16-5.03 5.44.4.34.75 1.01.75 2.04v3.02c0 .29.2.64.76.53A11 11 0 0 0 12 1Z"/>',
  arrow: '<path d="M5 19 19 5M6 5h13v13"/>',
  win: '<path fill="currentColor" stroke="none" d="m2 4 8.5-1v8H2zm10-1.2L22 1.5V11h-10zM2 12.5h8.5V21L2 20zm10 0h10v10L12 21z"/>',
  download: '<path d="M12 3v12m-5-5 5 5 5-5M4 15v5h16v-5"/>',
  copy: '<rect x="8" y="8" width="13" height="13" rx="3"/><path d="M15 5V4a1 1 0 0 0-1-1H5a2 2 0 0 0-2 2v9a1 1 0 0 0 1 1h1"/>',
  terminal: '<rect x="2" y="4" width="20" height="16" rx="3"/><path d="m6 9 3 3-3 3m6 0h5"/>',
  files: '<path d="M3 19V5q0-2 2-2h5l3 4h6q2 0 2 2v10q0 2-2 2H5q-2 0-2-2Z"/><path d="M3 11h18"/>',
  screen: '<rect x="2" y="3" width="20" height="14" rx="2"/><path d="M12 17v4m-5 0h10M5 11h3l2-4 3 7 2-4h4"/>',
  code: '<path d="m7 6-6 6 6 6m10 0 6-6-6-6m-3-3-4 18"/>',
};
function icon(id: keyof typeof icons, size = 20) {
  return `<svg width="${size}" height="${size}" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">${icons[id]}</svg>`;
}

const css = `
*{box-sizing:border-box}
:root{--ink:#161932;--muted:#565e78;--brand:#5948df;--line:#e3e5f2;--mono:Consolas,"Liberation Mono",monospace}
body{margin:0;color:var(--ink);font:16px/1.65 Inter,"Segoe UI","PingFang SC","Microsoft YaHei",system-ui,sans-serif;-webkit-font-smoothing:antialiased}
a{color:inherit;text-decoration:none}
a:hover{color:var(--brand)}
a,button{touch-action:manipulation}
button{font:inherit;cursor:pointer;border:0;color:inherit;background:none}
:focus-visible{outline:3px solid #8874ff;outline-offset:4px}
.skip{position:absolute;top:-100px;background:white}.skip:focus{top:10px;left:10px;z-index:5}
.wrap{width:min(1120px,88%);margin:auto}
header{border-bottom:1px solid #eeeef7}
.bar,.brand,nav,.action,.links,.installHead,.tabs,.line,.copy,.footer,.tag,h2,.git{display:flex;align-items:center}
.bar,.installHead,.footer{justify-content:space-between}
.bar{height:78px}
.brand{gap:10px;font:bold 23px/1 "Segoe UI",Arial,sans-serif;letter-spacing:-.9px}
.brand svg{filter:drop-shadow(0 3px 5px #6851ea2b)}
nav{gap:34px;font-size:14px;color:#42465e;font-weight:550}
.git{gap:8px;border:1px solid #dddfee;border-radius:10px;padding:8px 14px;color:var(--ink)}
main{overflow:hidden;background:radial-gradient(ellipse 52% 435px at 74% 265px,#e7e6ff 0%,#f6f7ff 55%,transparent),linear-gradient(#fdfdff,#f8f9ff 630px,white 930px)}
.hero{position:relative;padding:80px 0 72px}
.intro{position:relative;z-index:1;width:52%}
.tag{width:fit-content;font:600 13px/1.5 "Segoe UI","Microsoft YaHei",sans-serif;gap:9px;color:#5844d8;padding:5px 11px;border-radius:24px;background:#f0eeff;border:1px solid #dfdbff}
.tag:before{content:'';width:7px;height:7px;background:#7763ff;border-radius:50%}
h1,h2,h3,p{margin:0}
h1,h2,h3{text-wrap:balance}
h1{font-size:clamp(44px,4.65vw,67px);line-height:1.21;letter-spacing:-.045em;margin:21px 0 19px;font-weight:780}
h1 span{color:var(--brand);background:linear-gradient(105deg,#5046e5,#8559f6);background-clip:text;-webkit-text-fill-color:transparent}
.intro p{max-width:490px;color:var(--muted);font-size:17px;line-height:1.85;text-wrap:pretty}
.links{gap:14px;margin-top:31px}
#transfer{max-width:460px;margin:18px auto 0 0;font-size:14px;font-variant-numeric:tabular-nums;color:var(--muted)}
#transfer div{display:flex;align-items:center;flex-wrap:wrap;gap:10px}
#transfer span{margin-right:auto;overflow-wrap:anywhere}
#transfer a,#transfer button{padding:4px 0;text-decoration:underline;text-underline-offset:3px;color:var(--brand)}
#transfer progress{width:100%;height:9px;accent-color:var(--brand)}
@media(max-width:760px){#transfer{margin-inline:auto;text-align:left}}
.action{padding:14px 22px;border-radius:12px;gap:10px;background:white;border:1px solid #dbdef0;font-weight:600;justify-content:center;box-shadow:0 2px 4px #13215f08;transition:transform .16s}
.action:hover{border-color:#b0a3fa;transform:translateY(-2px)}
.primary,.primary:hover{color:white;border-color:transparent;background:linear-gradient(120deg,#5549e6,#7558f5);box-shadow:0 7px 16px #5e51ed2b}
.primary:hover{background:#4b3dd5}
.machine{position:absolute;right:-4.5%;width:55%;height:auto;top:50%;transform:translateY(-50%)}
#install{background:white;border:1px solid var(--line);border-radius:22px;padding:26px 30px 21px;box-shadow:0 10px 36px #3c38720a,0 2px 4px #47469806;position:relative}
h2{font-size:clamp(24px,2vw,30px);letter-spacing:-.03em;line-height:1.45}
#install h2{gap:12px;font-size:21px}
#install h2 svg{color:var(--brand)}
.tabs{padding:4px;background:#f2f3fa;border-radius:11px}
.tabs button{font:600 14px/1.5 "Segoe UI",Arial,sans-serif;color:#5b627d;border-radius:8px;padding:7px 17px}
.tabs button:hover{color:#4736c9}
.tabs [aria-pressed=true]{background:#fff;box-shadow:0 1px 5px #2b2e531a;color:var(--brand)}
.line{background:#191c34;border-radius:12px;padding:17px 19px;gap:15px;color:#f4f5ff;margin:18px 0 14px;min-height:76px}
code{font:15px/1.65 var(--mono);overflow-wrap:anywhere;min-width:0}
code b{color:#a9befc;font-weight:400}
.prompt{font:700 19px var(--mono);color:#b2a2ff;user-select:none}
.copy{margin-left:auto;white-space:nowrap;gap:8px;font-size:14px;justify-content:center;border-radius:8px;background:#ffffff0d;border:1px solid #ffffff2b;padding:8px 13px;min-width:94px}
.copy:hover{background:#ffffff25}
.hint,.footer{color:#606780;font-size:14px}
.hint a,article a,details a{color:var(--brand);font-weight:550}
.hint a:hover,article a:hover,details a:hover{text-decoration:underline}
section{scroll-margin-top:28px}
#features,#guide{padding-top:74px}
.columns{display:grid;grid-template-columns:repeat(3,1fr);gap:42px;margin-top:27px}
article svg{color:var(--brand)}
h3{font-size:19px;margin:10px 0 7px}
article p,details p{color:var(--muted);font-size:15px;line-height:1.85}
#guide{padding-bottom:80px}
details{border-bottom:1px solid var(--line);padding:18px 0}
details p{padding:12px 24px 2px 0}
summary{cursor:pointer;font-weight:600;list-style:none}
summary::-webkit-details-marker{display:none}
summary:after{content:'+';float:right;color:var(--brand);font:22px var(--mono)}
details[open] summary:after{content:'−'}
#guide h2{margin-bottom:14px}
.footer{padding:26px 0;border-top:1px solid var(--line);gap:12px;flex-wrap:wrap}
.footer a{margin-left:15px}
@media(max-width:970px){
 .wrap{width:91%}.hero{padding:58px 0}.intro p{font-size:16px}.action{padding:13px 14px;font-size:14px}
 .columns{gap:25px}.line code{font-size:14px}.machine{right:-6%}
}
@media(max-width:760px){
 .wrap{width:90%}.bar{height:66px}.brand{font-size:20px;gap:7px}.brand svg{width:30px}
 nav{gap:15px;font-size:13px}nav a:first-child,nav a:nth-child(2),.git span,.git svg:last-child{display:none}.git{padding:7px;border:none}
 .hero{padding:42px 0 6px}.intro{width:100%;text-align:center}.intro p{margin:auto;font-size:15px;max-width:400px}
 .tag{margin:auto}h1{font-size:clamp(36px,10.8vw,54px);margin:17px 0 14px}
 .links{justify-content:center;margin-top:22px;gap:10px}.action{padding:12px 16px;gap:7px}
 .machine{display:block;position:static;transform:none;width:min(95%,365px);margin:18px auto 0}
 .installHead{align-items:flex-start;flex-direction:column;gap:16px}#install{padding:21px 17px;border-radius:17px}
 .tabs{width:100%}.tabs button{flex:1;padding:9px 7px}.line{display:grid;grid-template-columns:1fr;padding:15px;gap:10px;margin:14px 0}
 .prompt{display:none}.copy{padding:7px 10px}.hint{font-size:13px}
 .columns{grid-template-columns:1fr;gap:26px}article{display:grid;grid-template-columns:32px 1fr;column-gap:11px}
 article h3{margin:0 0 5px}article p{grid-column:2}
 #features,#guide{padding-top:44px}#guide{padding-bottom:48px}.footer{font-size:13px}.footer a{margin:0 12px 0 0}
}
@media(max-width:380px){.action{font-size:13px;padding:12px 9px}.links{gap:6px}}
@media(prefers-reduced-motion:reduce){.action,.action:hover{transition:none;transform:none}}
@media(forced-colors:active){h1 span{-webkit-text-fill-color:currentColor}}
`;

const client = `
const buttons = Array.from(document.querySelectorAll(".tabs button"));
const panels = document.querySelectorAll(".command");
const feedback = document.querySelector("#feedback");
const hint = document.querySelector("#hint");
let active = 0, reset;
function choose(i) {
  active = i;
  buttons.forEach((btn,j) => {
    btn.setAttribute("aria-pressed", String(j === i));
    panels[j].hidden = j !== i;
  });
  hint.textContent = i === 2
    ? "在空目录执行，下载完成后运行 ./remoteagent。"
    : "在空目录执行，下载完成后双击 RemoteAgent.exe。";
  feedback.textContent = "复制";
}
buttons.forEach((button,i) => button.addEventListener("click", () => choose(i)));
if (/Linux/i.test(navigator.platform) && !/Android/i.test(navigator.userAgent)) choose(2);
document.querySelector("#copy").addEventListener("click", async () => {
  const target = panels[active];
  try {
    await navigator.clipboard.writeText(target.textContent);
    feedback.textContent = "已复制";
  } catch {
    const range = document.createRange();
    range.selectNodeContents(target);
    const selection = window.getSelection();
    selection.removeAllRanges();
    selection.addRange(range);
    feedback.textContent = "请手动复制";
  }
  clearTimeout(reset);
  reset = setTimeout(() => feedback.textContent = "复制",2200);
});
${downloadScript}
`;

const html = `<!doctype html>
<html lang="zh-CN"><head>
<meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>RemoteAgent · 单文件远程控制工具</title>
<meta name="description" content="RemoteAgent 将主控端与被控端放在同一个程序里。下载 Windows 或 Linux 单文件版，通过命令行或 ChatGPT 管理自己的电脑。">
<link rel="icon" href="data:image/svg+xml,${encodeURIComponent(icon('logo').replace('<svg ', '<svg xmlns="http://www.w3.org/2000/svg" '))}">
<style>${css}</style></head>
<body>
<a class="skip" href="#main">跳至正文</a>
<header><div class="wrap bar">
<a class="brand" href="/">${icon("logo",36)}RemoteAgent</a>
<nav aria-label="主导航">
<a href="#install">命令安装</a><a href="#features">功能介绍</a><a href="#guide">快速上手</a>
<a class="git" href="${repo}" aria-label="GitHub 仓库">${icon("github")}<span>GitHub</span>${icon("arrow",14)}</a>
</nav></div></header>
<main id="main"><div class="wrap">
<section class="hero" aria-labelledby="headline">
<div class="intro">
<a class="tag" href="${repo}/releases/latest"><span id="version">最新版本</span>${icon("arrow",13)}</a>
<h1 id="headline">远程控制，<br><span>一个文件就够了。</span></h1>
<p>RemoteAgent 将主控端与被控端合二为一。通过终端或 ChatGPT 管理电脑，执行命令、传输文件、查看设备状态。</p>
<div class="links">
<a class="action primary" href="${windows}" download="RemoteAgent.exe">${icon('win')}下载 Windows 版</a>
<a class="action" href="${linux}" download="remoteagent">${icon('download')}下载 Linux 版</a>
</div>
<div id="transfer" hidden>
<div><span id="transfer-state" role="status"></span><button type="button">取消</button><a href="${windows}" download>普通下载</a></div>
<progress max="1" value="0" aria-label="下载进度"></progress>
</div></div>
${illustration}
</section>
<section id="install" aria-labelledby="installTitle">
<div class="installHead"><h2 id="installTitle">${icon("terminal",25)}命令行安装</h2>
<div class="tabs" role="group" aria-label="选择终端">
${commands.map(([label],i)=>`<button type="button" aria-pressed="${i===0}">${label}</button>`).join("")}
</div></div>
<div class="line"><span class="prompt" aria-hidden="true">$</span>
${commands.map(([,cmd],i)=>`<code class="command" ${i?"hidden":""}>${cmd.replaceAll("&","&amp;").replace(/https:\/\/[^ ]+/,url=>"<b>"+url+"</b>")}</code>`).join("")}
<button id="copy" class="copy" type="button" aria-label="复制安装命令">${icon("copy",17)}<span id="feedback" aria-live="polite">复制</span></button></div>
<p class="hint"><span id="hint">在空目录执行，下载完成后双击 RemoteAgent.exe。</span>支持 Windows x64 与 Linux x86_64。 <a href="${repo}/releases/latest/download/SHA256SUMS">校验文件 ↗</a></p>
</section>
<section id="features"><h2>用 RemoteAgent 做什么？</h2>
<div class="columns">
<article>${icon("terminal",28)}<h3>远程终端</h3><p>在另一台电脑上运行命令或接入交互式终端。主控端断线后，运行中的任务仍可按编号继续查看。</p></article>
<article>${icon("files",28)}<h3>文件管理</h3><p>浏览目录树、搜索文本、批量读取文件。修改配置前可以预览差异，大文件分块传输时能查看进度。</p></article>
<article>${icon("screen",28)}<h3>设备状态</h3><p>查看 CPU、内存、磁盘和进程，也可以通过 ChatGPT 获取屏幕截图，查询设备上次在线的时间。</p></article>
</div></section>
<section id="guide"><h2>快速上手</h2>
<details open><summary>如何登录并连接自己的设备？</summary><p>已获云端授权的用户可在 ChatGPT 中发送「@RemoteAgent 生成配对码」。每台电脑按 <strong>5</strong> 输入各自的一次性登录码。已登录设备无需重复操作。<br>被控电脑按 <strong>2 → 1</strong>，主控电脑按 <strong>1</strong> 选择等待中的设备。同一台电脑可以打开两个窗口，选择「本机测试」。旧版主控输入 <code>/pair</code> 选择「我的设备」。核对两边校验串并在被控端确认。之后优先局域网直连，自动切换云端中转。</p></details>
<details><summary>如何只用局域网，不登录云端？</summary><p>两台电脑分别下载对应系统的同一个程序。Windows 双击 RemoteAgent.exe，Linux 在下载目录运行 <code>chmod +x remoteagent &amp;&amp; ./remoteagent</code>。<br>被控电脑按 <strong>2 → 2</strong>，选择局域网地址并生成一次性配对码，保持窗口打开。主控电脑按 <strong>1</strong>，选择「手动连接」中的局域网直连，填写地址、别名和配对码，核对指纹后连接。</p></details>
<details><summary>如何接入 ChatGPT？</summary><p>已获入口授权的用户可以在 ChatGPT 中连接 RemoteAgent，完成登录后发送「@RemoteAgent 生成配对码」。被控电脑按 <strong>2 → 3</strong>，启用完全控制。未登录时在 3 分钟内输入 6 位码，保持窗口打开。<a href="${repo}/blob/main/docs/mcp.md">查看 MCP 接入说明 ↗</a></p></details>
<details><summary>配对后对方能做什么？</summary><p>配对后，主控端能以被控电脑当前账户的身份运行命令。请只连接信任的主控机和云端入口。首次运行不会自动配对。退出被控端会停止受管任务和会话。</p></details>
<details><summary>如何更新程序？</summary><p>主菜单按 <strong>4</strong> 打开更新中心，再按 <strong>1</strong> 下载安装。重新打开程序后生效。<a href="${repo}/releases/latest">查看更新日志 ↗</a></p></details>
</section>
</div></main>
<footer class="wrap footer"><strong>RemoteAgent</strong><div><a href="${repo}#readme">使用文档</a><a href="${repo}/blob/main/LICENSE">许可证</a><a href="${repo}/releases">版本记录</a></div></footer>
<script nonce="__NONCE__">${client}</script></body></html>`;

export function home(method: string): Response {
  if (method !== "GET" && method !== "HEAD") return new Response(null, {status:405, headers:{Allow:"GET, HEAD"}});
  const nonce = crypto.randomUUID();
  return new Response(method === "HEAD" ? null : html.replace("__NONCE__",nonce), {headers:{
    "Content-Type":"text/html; charset=utf-8",
    "Content-Security-Policy":`default-src 'none'; style-src 'unsafe-inline'; img-src data:; script-src 'nonce-${nonce}'; connect-src 'self'; base-uri 'none'; frame-ancestors 'none'; form-action 'none'`,
    "Referrer-Policy":"no-referrer",
    "X-Content-Type-Options":"nosniff",
    "Cache-Control":"no-store",
  }});
}
