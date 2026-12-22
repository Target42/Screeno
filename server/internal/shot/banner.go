package shot

// hideConsentJS blendet Cookie-Banner aus. Das Skript läuft vor den Skripten
// der Seite und noch einmal vor jeder Aufnahme. Es klickt nichts an.
const hideConsentJS = `(function () {
  if (window.__screenoHideConsent) {
    window.__screenoHideConsent();
    return;
  }
  const known = [
    "#onetrust-consent-sdk", "#onetrust-banner-sdk", ".onetrust-pc-dark-filter",
    "#CybotCookiebotDialog", "#CybotCookiebotDialogBodyUnderlay", "#CookiebotWidget",
    "#usercentrics-root", "#usercentrics-cmp-ui",
    "#didomi-host", "#didomi-popup", ".didomi-popup-backdrop",
    "#cmpbox", "#cmpbox2", "#cmpwrapper", ".cmpboxBG", ".cmpwrapper",
    "#iubenda-cs-banner", ".iubenda-cs-container",
    "#BorlabsCookieBox", ".brlbs-cmpnt-container", "#BorlabsCookieWidget",
    "#cmplz-cookiebanner-container", ".cmplz-cookiebanner", ".cmplz-blocked-content-notice",
    ".cky-consent-container", ".cky-overlay", ".cky-btn-revisit-wrapper",
    ".qc-cmp2-container", "#qc-cmp2-ui",
    ".fc-consent-root", ".fc-dialog-container",
    "[id^='sp_message_container']", "iframe[id^='sp_message_iframe']",
    "#truste-consent-track", ".truste_box_overlay", ".truste_overlay",
    "#hs-eu-cookie-confirmation",
    "#shopify-pc__banner",
    "#ccc", "#ccc-overlay", "#ccc-notify",
    "#tarteaucitronRoot", "#tarteaucitronAlertBig",
    "#cc-main", ".cc-window", ".cc-banner", ".cc-revoke",
    "#cookie-law-info-bar", "#cookie-law-info-again", ".cli-modal-backdrop",
    "#moove_gdpr_cookie_info_bar", "#moove_gdpr_cookie_modal",
    "#cookie-notice", ".cookie-notice-container",
    "#cookieConsent", "#cookie-consent", ".cookie-consent",
    "#cookie-banner", ".cookie-banner", "#cookiebanner", ".cookiebanner",
    "#gdpr-cookie-message", ".js-cookie-consent",
    ".osano-cm-window", ".osano-cm-dialog",
    "#termly-code-snippet-support", ".t-consentPrompt",
    "[data-cookiefirst-widget]",
    ".klaro .cookie-notice", ".klaro .cookie-modal",
    "#ccm-widget", ".ccm-root", ".ccm-modal-backdrop",
    "#ppms_cm_popup_overlay", "#ppms_cm_consent_bar"
  ];
  const styleId = "screeno-hide-consent";
  function ensureStyle() {
    if (document.getElementById(styleId)) return;
    const style = document.createElement("style");
    style.id = styleId;
    style.textContent = known.join(",") +
      "{display:none!important;visibility:hidden!important;pointer-events:none!important}" +
      "html,body{overflow:auto!important}";
    (document.head || document.documentElement).appendChild(style);
  }
  function visibleBox(el) {
    const st = getComputedStyle(el);
    if (st.display === "none" || st.visibility === "hidden" || Number(st.opacity) === 0) return false;
    const r = el.getBoundingClientRect();
    return r.width >= 80 && r.height >= 36;
  }
  function looksLikeBanner(el) {
    const st = getComputedStyle(el);
    if (st.position !== "fixed" && st.position !== "sticky") return false;
    if (!visibleBox(el)) return false;
    const text = (el.innerText || "").replace(/\s+/g, " ").trim();
    if (text.length < 24 || text.length > 1800) return false;
    if (!/(cookie|cookies|consent|einwilligung)/i.test(text)) return false;
    if (!el.querySelector("button, [role='button'], a, input[type='button'], input[type='submit']")) return false;
    return true;
  }
  function hideUnknown() {
    const root = document.body;
    if (!root) return;
    for (const el of root.querySelectorAll("*")) {
      if (looksLikeBanner(el)) el.style.setProperty("display", "none", "important");
    }
  }
  function unlock() {
    for (const el of [document.documentElement, document.body]) {
      if (!el) continue;
      el.style.setProperty("overflow", "auto", "important");
      el.classList.remove("modal-open", "overflow-hidden", "no-scroll", "cookie-notice-visible");
    }
  }
  function hide() {
    ensureStyle();
    hideUnknown();
    unlock();
  }
  window.__screenoHideConsent = hide;
  hide();
  let pending = 0;
  const obs = new MutationObserver(function () {
    if (pending) return;
    pending = setTimeout(function () {
      pending = 0;
      hide();
    }, 40);
  });
  obs.observe(document.documentElement, { childList: true, subtree: true });
})();`
