// A token declared in code and used in the stylesheet, in both shapes the
// parser reads: a quoted object key and a whole-name literal.
export const theme = {
  '--color-canvas': 'white',
};

export const setSpace = (value: string) =>
  style.setProperty('--space-4', value);

const key = `--font-display`;
