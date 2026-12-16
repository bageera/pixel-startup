// G36-C3: probe that swaps the placeholder bg for the real office art
// (was the second inline script; module-time side effect, DOM already parsed).
(function() {
    const officeAssetPath = 'assets/oficina.png';
    const previewEl = document.getElementById("officePreview") as HTMLImageElement | null;
    const probe = new Image();
    probe.onload = () => {
        document.documentElement.style.setProperty('--office-bg-url', `url('${officeAssetPath}')`);
        if (previewEl) {
            previewEl.src = officeAssetPath;
        }
    };
    probe.src = officeAssetPath;
})();

