// Public identifiers only. Google Analytics activates only when a real GA4
// Measurement ID (G-...) is configured here or via GA_MEASUREMENT_ID at build time.
window.PAPRIKA_ANALYTICS = Object.freeze({
  enabled: false,
  origin: "https://paprikacd.github.io",
  gaMeasurementId: "",
  // Must be verified in GA4 Admin before enabling: no Enhanced Measurement, Google Signals,
  // user-provided data, advertising links or cross-domain measurement.
  gaPrivacyReviewed: false,
  flaggrEnabled: true,
});
