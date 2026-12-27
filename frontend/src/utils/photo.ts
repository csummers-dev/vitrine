/** A photo's camera, from its EXIF make and model. Many cameras repeat the make
 *  in the model ("Canon" + "Canon EOS R6"), or give a longer company name
 *  ("NIKON CORPORATION" + "NIKON Z 6"), so a make the model already starts
 *  with is left out. */
export function cameraName(make: unknown, model: unknown): string {
  const text = (v: unknown) => (typeof v === "string" ? v.trim() : "");
  const [brand, name] = [text(make), text(model)];
  const first = brand.split(/\s+/)[0].toLowerCase();
  const repeated = first !== "" && name.toLowerCase().split(/\s+/)[0] === first;
  return repeated ? name : [brand, name].filter(Boolean).join(" ");
}
