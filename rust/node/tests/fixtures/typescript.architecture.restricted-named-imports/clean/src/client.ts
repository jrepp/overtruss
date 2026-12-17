import { open } from "./adapter.js";
import { close } from "storage";

export const run = () => {
  const h = open();
  close(h);
};
