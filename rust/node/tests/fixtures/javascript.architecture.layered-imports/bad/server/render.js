import { page } from '../web/page.js';
import { renderToString } from 'react-dom/server';
import React from 'react';
export const html = () => renderToString(React.createElement(page));
