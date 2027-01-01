// Intl.Locale.prototype.maximize() and minimize() must re-canonicalize the
// resulting language tag after adding or removing likely subtags.

{
  const loc = new Intl.Locale("und-CN-guoyu");
  const max = loc.maximize();
  assert.sameValue(max.toString(), "zh-Hans-CN");
  assert.sameValue(max.baseName, "zh-Hans-CN");
  assert.sameValue(max.variants, undefined);

  const min = loc.minimize();
  assert.sameValue(min.toString(), "zh");
  assert.sameValue(min.baseName, "zh");
  assert.sameValue(min.variants, undefined);

  // Receiver must remain unchanged.
  assert.sameValue(loc.toString(), "und-CN-guoyu");
  assert.sameValue(loc.variants, "guoyu");
}
