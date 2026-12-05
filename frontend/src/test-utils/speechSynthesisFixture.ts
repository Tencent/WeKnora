export function speechSynthesisFixture() {
  const spoken: SpeechSynthesisUtterance[] = []
  const calls: string[] = []
  const voice = { name: 'Fixture local English', lang: 'en-US', localService: true } as SpeechSynthesisVoice
  const engine = {
    paused: false,
    speak(item: SpeechSynthesisUtterance) { spoken.push(item) },
    cancel() { calls.push('cancel') },
    pause() { calls.push('pause'); engine.paused = true },
    resume() { calls.push('resume'); engine.paused = false },
    getVoices: () => [voice],
  }
  const utterance = (text: string) => ({
    text, lang: '', rate: 1, volume: 1, voice: null, onend: null, onerror: null,
  }) as unknown as SpeechSynthesisUtterance
  return {
    engine, utterance, spoken, calls, voice,
    end(index: number) { const item = spoken[index]!; item.onend?.call(item, {} as SpeechSynthesisEvent) },
    error(index: number) { const item = spoken[index]!; item.onerror?.call(item, {} as SpeechSynthesisErrorEvent) },
  }
}
