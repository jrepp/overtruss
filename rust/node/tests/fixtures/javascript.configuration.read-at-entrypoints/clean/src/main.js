import { connect } from './db.js';
connect(process.env.DATABASE_URL, process.env.DB_POOL);
