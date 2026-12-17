import { useEffect, useState } from 'react';
import { Text, type TextStyle } from 'react-native';
import { useFrameCallback, useSharedValue } from 'react-native-reanimated';

const SAMPLE_MS = 500;
/** One log line per 10 samples (5 s), so a run can be read back from Metro. */
const LOG_EVERY = 10;

/**
 * Task 10.0: frames per second on the UI thread (where the map and
 * Reanimated draw) and on the JS thread (React, marker layout).
 */
export default function DevFpsMeter({ label, style }: { label: string; style: TextStyle }) {
  const uiFrames = useSharedValue(0);
  useFrameCallback(() => {
    uiFrames.value += 1;
  });
  const [fps, setFps] = useState({ ui: 0, js: 0 });

  useEffect(() => {
    let jsFrames = 0;
    let raf = requestAnimationFrame(function loop() {
      jsFrames += 1;
      raf = requestAnimationFrame(loop);
    });
    let last = Date.now();
    let samples = 0;
    let minUi = Infinity;
    const id = setInterval(() => {
      const now = Date.now();
      const s = (now - last) / 1000;
      last = now;
      const next = { ui: Math.round(uiFrames.value / s), js: Math.round(jsFrames / s) };
      uiFrames.value = 0;
      jsFrames = 0;
      setFps(next);
      minUi = Math.min(minUi, next.ui);
      samples += 1;
      if (samples % LOG_EVERY === 0) {
        console.log(`[look] ${label}: ui=${next.ui} js=${next.js} (min ui ${minUi} in 5 s)`);
        minUi = Infinity;
      }
    }, SAMPLE_MS);
    return () => {
      cancelAnimationFrame(raf);
      clearInterval(id);
    };
  }, [uiFrames, label]);

  return (
    <Text style={style}>
      UI {fps.ui} · JS {fps.js}
    </Text>
  );
}
