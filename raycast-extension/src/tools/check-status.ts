import { checkStatus } from "../lib/ai";
import { withAI } from "../lib/connection";

export default async function tool() {
  return withAI(checkStatus);
}
