// 16 像素的线条图标，线宽与颜色由 Icon.vue 统一。
export const icons = {
  home: '<path d="M2.5 7 8 2.5 13.5 7v6.5h-11z"/>',
  serial: '<path d="M2.5 4.5h11l-1.3 6.2a1 1 0 0 1-1 .8H4.8a1 1 0 0 1-1-.8z"/><path d="M5.5 7h0M8 7h0M10.5 7h0M6.8 9.2h0M9.2 9.2h0"/>',
  usb: '<path d="M5.5 6.5V2.5h5v4M4 6.5h8v3.5a3 3 0 0 1-3 3H7a3 3 0 0 1-3-3z"/>',
  net: '<path d="M6 2.5h4v3H6zM2 10.5h4v3H2zM10 10.5h4v3h-4zM8 5.5V8M4 10.5V8h8v2.5"/>',
  forward: '<path d="M2.5 3v10M13.5 3v10M5 8h6M8.5 5.5 11 8l-2.5 2.5"/>',
  pc: '<path d="M2 3h12v8H2zM5.5 13.5h5M8 11v2.5"/>',
  key: '<circle cx="5" cy="8" r="2.8"/><path d="M7.8 8H14v2.5M11.5 8v2"/>',
  copy: '<path d="M5.5 5.5h8v8h-8zM10.5 5.5v-3h-8v8h3"/>',
  plus: '<path d="M8 3v10M3 8h10"/>',
  del: '<path d="M3 4.5h10M6.5 4.5v-2h3v2M4.5 4.5l.6 9h5.8l.6-9"/>',
  dl: '<path d="M8 2.5v7.5M5 7.5 8 10.5l3-3M3 13.5h10"/>',
  menu: '<path d="M2.5 4h11M2.5 8h11M2.5 12h11"/>',
  reset: '<path d="M13 8a5 5 0 1 1-1.5-3.5M13 2.5v3h-3"/>',
  pause: '<path d="M5.5 3.5v9M10.5 3.5v9"/>',
  clear: '<path d="M9.5 3 13 6.5 7.5 12h-3L2.5 10zM5.8 6.700l3.5 3.5M7.5 13.5h6"/>',
  copytime: '<path d="M4.5 9.5h-2v-7h7v2"/><circle cx="10" cy="10" r="4"/><path d="M10 8v2l1.3.8"/>',
  clock: '<circle cx="8" cy="8" r="5.5"/><path d="M8 5v3l2 1.5"/>',
  cut: '<path d="M6.5 9.5 4.8 11.2a2.1 2.1 0 0 1-3-3L4 6M9.5 6.5l1.700-1.700a2.1 2.1 0 0 1 3 3L12 10M5.5 3v1.5M3 5.5h1.5M10.5 11.5V13M11.5 10.5H13"/>',
  close: '<path d="M4 4l8 8M12 4l-8 8"/>',
  play: '<path d="M5.5 3.5v9l7-4.5z"/>',
  edit: '<path d="M3 13l.6-2.8L10.5 3.3l2.2 2.2-6.9 6.9zM9 4.8l2.2 2.2"/>',
  open: '<path d="M9 3h4v4M13 3 7.5 8.5M11.5 9v4H3V4.5h4"/>',
} as const

export type IconName = keyof typeof icons
