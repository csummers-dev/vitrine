import { StatusError } from "@/api/utils";

/** What's wrong when saving an account fails. */
export interface AccountProblem {
  /** `confirm`: the password of the person saving. `password`: the new
   *  password being set. `other`: anything else. */
  about: "confirm" | "password" | "other";
  message: string;
}

/**
 * Two passwords can be wrong when an admin sets someone's password: their own
 * (typed to confirm) and the new one. The server answers 400 for both, so tell
 * them apart by what it says, e.g. "400 Bad Request (password is too easy)".
 */
export function accountProblem(e: unknown): AccountProblem {
  const raw = e instanceof Error ? e.message : String(e);
  const detail = /\((.+)\)\s*$/.exec(raw)?.[1] ?? raw;

  if (/current password is incorrect/i.test(detail))
    return {
      about: "confirm",
      message: "That isn't your password. Please try again.",
    };
  const short = /password is too short.*?(\d+)/i.exec(detail);
  if (short)
    return {
      about: "password",
      message: `The new password is too short. Use at least ${short[1]} characters.`,
    };
  if (/password is too easy/i.test(detail))
    return {
      about: "password",
      message: "The new password is too common. Choose another one.",
    };
  if (/password is empty/i.test(detail))
    return { about: "password", message: "Enter a password for this user." };
  if (e instanceof StatusError && e.status === 403)
    return {
      about: "other",
      message: "You don't have permission to change this.",
    };
  return { about: "other", message: detail };
}
