import { describe, expect, it } from "vitest";
import { StatusError } from "@/api/utils";
import { accountProblem } from "@/utils/accountErrors";

const bad = (why: string) =>
  accountProblem(new StatusError(`400 Bad Request (${why})\n`, 400));

describe("accountProblem", () => {
  it("knows the confirming password from the new one", () => {
    expect(bad("the current password is incorrect").about).toBe("confirm");
    // These used to read "Incorrect password".
    expect(bad("password is too short, minimum length is 12")).toEqual({
      about: "password",
      message: "The new password is too short. Use at least 12 characters.",
    });
    expect(bad("password is too easy").about).toBe("password");
    expect(bad("password is empty").about).toBe("password");
  });

  it("passes other problems on in plain words", () => {
    expect(bad("permission to share requires permission to download")).toEqual({
      about: "other",
      message: "permission to share requires permission to download",
    });
    const forbidden = accountProblem(new StatusError("403 Forbidden", 403));
    expect(forbidden.about).toBe("other");
    expect(forbidden.message).toContain("permission");
  });
});
