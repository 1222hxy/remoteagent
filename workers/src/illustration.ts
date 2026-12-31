// Self-contained, decorative illustration for the public landing page.
export const illustration = `<svg viewBox="0 0 620 474" aria-hidden="true" class="machine" fill="none" xmlns="http://www.w3.org/2000/svg">
<defs>
 <linearGradient id="metal"><stop stop-color="#c6cbff"/><stop offset=".025" stop-color="#f7faff"/><stop offset=".47" stop-color="#c8d1ff"/><stop offset=".51" stop-color="#eff1ff"/><stop offset=".56" stop-color="#aaaefb"/><stop offset=".94" stop-color="#b0bbff"/><stop offset="1" stop-color="#e4eaff"/></linearGradient>
 <linearGradient id="face" x2=".7" y2="1"><stop stop-color="#e4eaff"/><stop offset=".55" stop-color="white"/><stop offset="1" stop-color="#eaecff"/></linearGradient>
 <linearGradient id="edge"><stop stop-color="#625bff"/><stop offset=".1" stop-color="#8886ff"/><stop offset=".46" stop-color="#6955ff"/><stop offset=".51" stop-color="#939aff"/><stop offset=".56" stop-color="#4931ee"/><stop offset=".94" stop-color="#5244ed"/><stop offset="1" stop-color="#8585ff"/></linearGradient>
 <linearGradient id="violet" x2="1" y2="1"><stop stop-color="#bcbfff"/><stop offset=".5" stop-color="#837bff"/><stop offset="1" stop-color="#4a34ed"/></linearGradient>
 <linearGradient id="screen" x1="0" y1="1" x2="1" y2="0"><stop stop-color="#191a43"/><stop offset=".65" stop-color="#302e6b"/><stop offset="1" stop-color="#5954ab"/></linearGradient>
 <linearGradient id="rim" x1="0" y1=".2" x2=".88" y2=".8"><stop stop-color="#fff"/><stop offset=".38" stop-color="#ced8ff"/><stop offset=".82" stop-color="#f9faff"/><stop offset="1" stop-color="#8795ed"/></linearGradient>
 <linearGradient id="wire"><stop stop-color="#bbbaff" stop-opacity="0"/><stop offset=".25" stop-color="#928cfe"/><stop offset=".75" stop-color="#8c89fd"/><stop offset="1" stop-color="#bbbaff" stop-opacity="0"/></linearGradient>
 <filter id="soft" x="-50%" y="-100%" width="200%" height="300%"><feGaussianBlur stdDeviation="13"/></filter>
 <filter id="glow" x="-50%" y="-100%" width="200%" height="300%"><feGaussianBlur stdDeviation="5"/></filter>
 <pattern id="grid" width="84" height="42" patternUnits="userSpaceOnUse"><path d="M0 0 84 42M0 42 84 0" stroke="#8784d9" stroke-width=".65" opacity=".28"/></pattern>
 <radialGradient id="fade"><stop offset=".45" stop-color="white"/><stop offset="1" stop-color="white" stop-opacity="0"/></radialGradient>
 <mask id="floor"><ellipse cx="318" cy="277" rx="361" ry="219" fill="url(#fade)"/></mask>
 <path id="top" d="M-167 -12 -24 -83 Q0 -95 24 -83 L167 -12 Q191 0 167 12 L24 83 Q0 95 -24 83 L-167 12 Q-191 0 -167 -12Z"/>
 <path id="side" d="M-179 0V24Q-179 31 -167 37L-24 108Q0 120 24 108L167 37Q179 31 179 24V0Z"/>
 <g id="block"><use href="#side" fill="url(#metal)" stroke="#a2adee"/><use href="#top" fill="url(#face)" stroke="white" stroke-width="2"/></g>
 <g id="light"><ellipse rx="13" ry="6.5" fill="#c5c7ff"/><ellipse cy="-2" rx="11" ry="5.5" fill="white"/><ellipse cy="-2" rx="6" ry="3" fill="#6d5dfd"/></g>
 <g id="cube"><path d="M0 0 32 -16 64 0 32 16Z" fill="#c8cbff"/><path d="M0 0 32 16V52L0 36Z" fill="url(#violet)"/><path d="M32 16 64 0V36L32 52Z" fill="url(#edge)"/><path stroke="#fff" d="m0 0 32 16 32-16M32 16v36" opacity=".72"/></g>
</defs>
<rect width="620" height="474" fill="url(#grid)" mask="url(#floor)"/>
<g stroke="url(#wire)" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
 <path d="m0 200 111 55 60-30 248 125 70-35 131 65"/>
 <path d="m0 372 104-52 41 20 385-192 90 45"/>
 <path d="m0 388 104-52 41 20 389-194 86 43" stroke-dasharray="3 6"/>
 <path d="m9 97 103 51v58l186 93 135-67 93 46 94-47"/>
</g>
<use href="#light" x="104" y="320"/><use href="#light" x="528" y="278"/><use href="#light" x="112" y="207"/>
<g transform="translate(313 270)">
 <use href="#top" transform="translate(0 79) scale(1.04 1.02)" fill="#4d41c3" opacity=".26" filter="url(#soft)"/>
 <use href="#block" y="43"/>
 <use href="#top" y="44" fill="#5243f1" filter="url(#glow)" opacity=".42"/>
 <g transform="translate(0 13)"><use href="#side" fill="url(#edge)"/><use href="#top" fill="url(#violet)"/></g>
 <path d="m-160 34 133 66q27 14 54 0l130-65" stroke="#b6e3ff" stroke-width="3" filter="url(#glow)"/>
 <use href="#block" y="-18"/>
 <use href="#top" transform="translate(0 -18) scale(.89)" stroke="#c7ceff" stroke-width="1.4"/>
 <g stroke="#6858ee" stroke-width="5" stroke-linecap="round"><path d="m-146 23 26 13"/><path d="m-109 41 1 .5" stroke="#959ff7"/></g>
 <g stroke="#7373da" stroke-width="3" stroke-linecap="round"><path d="M114 35v7m8-11v7m8-11v7m8-11v7m8-11v7"/></g>
 <ellipse rx="124" ry="26" fill="#5954b9" opacity=".42" transform="translate(1 -9) rotate(22)" filter="url(#soft)"/>
</g>
<g transform="matrix(1 .38 0 1 186 12)">
 <rect x="17" y="-14" width="244" height="184" rx="22" fill="url(#rim)" stroke="#939dee"/>
 <path d="M8 6 25-9Q31-14 41-14H239Q261-14 261 8V148Q261 161 253 167L236 181 225 9Z" fill="url(#rim)" stroke="#a2aff2"/>
 <rect width="244" height="184" rx="22" fill="#eff1ff" stroke="white" stroke-width="2"/>
 <rect x="6" y="6" width="232" height="172" rx="17" fill="url(#screen)" stroke="#abb7f7" stroke-width="2"/>
 <path d="M8 40H236" stroke="#acbaff" opacity=".32"/>
 <circle cx="26" cy="24" r="4" fill="#ffacae"/><circle cx="41" cy="24" r="4" fill="#ffdf94"/><circle cx="56" cy="24" r="4" fill="#78e6ce"/>
 <path d="m48 81 30 24-30 25" stroke="#f5f7ff" stroke-width="13" stroke-linejoin="round" stroke-linecap="round"/>
 <path d="M94 130H137" stroke="#acafff" stroke-width="12" stroke-linecap="round"/>
 <path d="M170 69h38m-22 14h22m-46 14h46" stroke="#a5a5ff" opacity=".5" stroke-width="5" stroke-linecap="round"/>
</g>
<g transform="translate(490 110) scale(.82)"><use href="#cube"/></g>
<g transform="translate(83 165) scale(.55)"><use href="#cube"/></g>
<g transform="translate(446 371) scale(.39)"><use href="#cube"/></g>
<path d="m509 169v43m-406-4v23" stroke="#9799ff" stroke-dasharray="3 5" stroke-width="1.7"/>
</svg>`;
