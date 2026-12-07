// A template-built name is acknowledged but never resolved, so it is
// neither a definition nor a finding here.
const banner = `var(--color-${name})`;

export const theme = <div data-theme="var(--color-canvas-dark)" />;
