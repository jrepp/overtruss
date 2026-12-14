import fs from 'fs';
const db = require('../server/db');
export const page = () => fs.readFileSync(db.path);
