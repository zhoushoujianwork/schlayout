/* EasyEDA Pro extension entry for SchLayout (IIFE with globalName = edaEsbuildExportName). */
var edaEsbuildExportName = (() => {
  const HEADER_MENUS = {
    home: [
      {
        id: 'SchLayout',
        title: 'SchLayout',
        menuItems: [
          { id: 'OpenPlanner', title: '智能分区重排预览 (WASM)', registerFn: 'openPlanner' },
          { id: 'About', title: 'About SchLayout', registerFn: 'about' },
        ],
      },
    ],
    sch: [
      {
        id: 'SchLayout',
        title: 'SchLayout',
        menuItems: [
          { id: 'OpenPlanner', title: '智能分区重排预览 (WASM)', registerFn: 'openPlanner' },
          { id: 'About', title: 'About SchLayout', registerFn: 'about' },
        ],
      },
    ],
  };

  let menuScheduled = false;
  async function ensureMenus() {
    if (menuScheduled || typeof eda === 'undefined' || !eda.sys_HeaderMenu) return;
    menuScheduled = true;
    for (const ms of [0, 1000, 3000, 8000]) {
      if (ms > 0) await new Promise(r => setTimeout(r, ms));
      try {
        await eda.sys_HeaderMenu.insertHeaderMenus(HEADER_MENUS);
      } catch {}
    }
  }

  void ensureMenus();

  function activate() {
    void ensureMenus();
  }

  function openPlanner() {
    if (typeof eda === 'undefined' || !eda.sys_IFrame) return;
    eda.sys_IFrame.openIFrame('/iframe/index.html', 1080, 740, 'schlayout-planner', {
      maximizeButton: true,
      minimizeButton: true,
      title: 'SchLayout — 原理图智能分区重排 (WASM)',
    });
  }

  function about() {
    if (typeof eda === 'undefined' || !eda.sys_Dialog) return;
    eda.sys_Dialog.showInformationMessage(
      'SchLayout v0.4.0\nDeterministic Schematic Zoned Auto-Layout Engine (Go WASM).\nhttps://github.com/zhoushoujianwork/schlayout',
      'About SchLayout',
    );
  }

  return { activate, openPlanner, about };
})();
