import AVFoundation

/// The caller's side of a huddle's ring (.ai/huddles.md, "The caller's side of a ring"): the ringback tone while the
/// called people have not answered, a chirp at the answer, three short beeps when nobody answers. The tone is made
/// here (a WAV in memory, no sound file) and plays through the audio session the huddle already set: WebRTC's
/// `playAndRecord`, so it takes the call's route (earpiece, loudspeaker or headphones, `OrbitAudioRoute`) and plays
/// with the ringer switch on silent, as a phone call's tone does. It is never sent to the call. The same player plays
/// the reconnect cue (.ai/huddles.md, "Reconnect cue"): soft short beeps while the call is lost.
///
/// Everything here runs on the main queue.
final class OrbitRingback {
  static let shared = OrbitRingback()

  private var player: AVAudioPlayer?
  private let rate = 16_000.0

  /// Plays `cue`: "ringback" and "reconnecting" loop (`frequencies` together, `onMs` on, `offMs` off) until `stop`;
  /// "connected" and "ended" play once.
  func play(cue: String, frequencies: [Double], onMs: Double, offMs: Double) {
    stop()
    var parts: [(frequencies: [Double], seconds: Double)]
    switch cue {
    case "ringback", "reconnecting":
      parts = [(frequencies, onMs / 1000), ([], offMs / 1000)]
    case "connected":
      parts = [([880], 0.09), ([], 0.02), ([1320], 0.12)]
    default:
      parts = []
      for _ in 0..<3 {
        parts += [([480, 620], 0.25), ([], 0.25)]
      }
    }
    guard let player = try? AVAudioPlayer(data: wav(parts)) else {
      return
    }
    player.numberOfLoops = cue == "ringback" || cue == "reconnecting" ? -1 : 0
    // the reconnect beeps are softer: the person may still hear somebody else
    player.volume = cue == "reconnecting" ? 0.3 : 0.6
    player.prepareToPlay()
    player.play()
    self.player = player
  }

  func stop() {
    player?.stop()
    player = nil
  }

  /// 16-bit mono PCM in a WAV file: each part's frequencies together, with 20 ms soft edges.
  private func wav(_ parts: [(frequencies: [Double], seconds: Double)]) -> Data {
    var samples: [Int16] = []
    for part in parts {
      let count = Int(part.seconds * rate)
      let edge = Double(Int(0.02 * rate))
      for index in 0..<count {
        guard !part.frequencies.isEmpty else {
          samples.append(0)
          continue
        }
        let time = Double(index) / rate
        var value = 0.0
        for frequency in part.frequencies {
          value += sin(2 * .pi * frequency * time)
        }
        let fade = min(1, Double(index) / edge, Double(count - index) / edge)
        samples.append(Int16(value / Double(part.frequencies.count) * fade * 0.5 * Double(Int16.max)))
      }
    }
    var data = Data()
    func put<T: FixedWidthInteger>(_ value: T) {
      withUnsafeBytes(of: value.littleEndian) { data.append(contentsOf: $0) }
    }
    let bytes = UInt32(samples.count * 2)
    data.append(contentsOf: Array("RIFF".utf8))
    put(36 + bytes)
    data.append(contentsOf: Array("WAVEfmt ".utf8))
    put(UInt32(16))
    put(UInt16(1))
    put(UInt16(1))
    put(UInt32(rate))
    put(UInt32(rate) * 2)
    put(UInt16(2))
    put(UInt16(16))
    data.append(contentsOf: Array("data".utf8))
    put(bytes)
    for sample in samples {
      put(sample)
    }
    return data
  }
}
