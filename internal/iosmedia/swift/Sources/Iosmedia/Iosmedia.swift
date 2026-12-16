import AVFoundation
import CoreMedia
import Foundation
import MediaPlayer
import QuartzCore
import UIKit

func makeAudioEngine() -> any AudioEngine {
    IOSAudioEngine()
}

@MainActor
func makeVideoView() -> any VideoView {
    IOSVideoView()
}

private func durationToSeconds(_ d: Duration) -> Double {
    let c = d.components
    return Double(c.seconds) + Double(c.attoseconds) / 1_000_000_000_000_000_000.0
}

private func secondsToDuration(_ seconds: Double) -> Duration {
    guard seconds.isFinite && seconds > 0 else { return .zero }
    return .milliseconds(Int64((seconds * 1000.0).rounded()))
}

private func validSeconds(_ time: CMTime) -> Double? {
    guard time.isValid && !time.isIndefinite else { return nil }
    let s = CMTimeGetSeconds(time)
    guard s.isFinite && s >= 0 else { return nil }
    return s
}

private func clampDouble(_ value: Double, min lo: Double, max hi: Double) -> Double {
    if value < lo { return lo }
    if value > hi { return hi }
    return value
}

/// IOSAudioHub 持有全局唯一的后台 AVPlayer、AVAudioSession 与 MPNowPlayingInfoCenter 控制器，
/// 所有 AVFoundation / MediaPlayer 状态变更均串行派发至主队列，同时通过轻量锁维护只读快照，
/// 避免 Go 锁与 iOS 主线程之间发生同步阻塞或死锁。
private final class IOSAudioHub {
    static let shared = IOSAudioHub()

    private struct StateAnchor {
        var playing: Bool = false
        var buffering: Bool = false
        var ended: Bool = false
        var positionMs: Int64 = 0
        var durationMs: Int64 = 0
        var speed: Float = 1.0
        var anchorMediaTime: CFTimeInterval = 0
        var error: String = ""
    }

    private struct TrackMetadata {
        var title: String = ""
        var artist: String = ""
        var album: String = ""
        var artwork: MPMediaItemArtwork?
        var durationSec: Double = 0
        var hasMetadata: Bool = false
    }

    private let snapshotLock = NSLock()
    private var snapshot = StateAnchor()
    private var snapshotEpoch: UInt64 = 0

    private let listenerLock = NSLock()
    private var commandListeners: [UUID: @Sendable (CommandType, Duration) -> Void] = [:]
    private var endedListeners: [UUID: @Sendable () -> Void] = [:]
    private var stateListeners: [UUID: @Sendable (Bool) -> Void] = [:]

    // 以下状态仅在主线程读写。
    private let player: AVPlayer = {
        let p = AVPlayer()
        p.automaticallyWaitsToMinimizeStalling = true
        p.actionAtItemEnd = .pause
        p.audiovisualBackgroundPlaybackPolicy = .continuesIfPossible
        return p
    }()

    private var setupDone = false
    private var sessionConfigured = false
    private var generation: UInt64 = 0
    private var appliedEpoch: UInt64 = 0
    private var seekToken: UInt64 = 0
    private var desiredVolume: Float = 1.0
    private var desiredSpeed: Float = 1.0
    private var wantsPlay = false
    private var pendingSeekSeconds: Double?
    private var resumeAfterInterruption = false
    private var interruptionPauseEchoCount = 0
    private var transitionBgTaskID: UIBackgroundTaskIdentifier = .invalid
    private var transitionBgTaskToken: UInt64 = 0
    private var transitionGraceStopAllowed = false
    private var lastNotifiedPlaying = false
    private var currentMeta = TrackMetadata()

    private var playerTimeControlObs: NSKeyValueObservation?
    private var itemStatusObs: NSKeyValueObservation?
    private var itemDurationObs: NSKeyValueObservation?
    private var periodicTimeObserver: Any?
    private var itemEndObserver: NSObjectProtocol?
    private var itemFailObserver: NSObjectProtocol?
    private var interruptionObserver: NSObjectProtocol?
    private var routeChangeObserver: NSObjectProtocol?
    private var mediaResetObserver: NSObjectProtocol?

    private init() {}

    private func ensureSetupOnMain() {
        if setupDone { return }
        setupDone = true

        playerTimeControlObs = player.observe(\.timeControlStatus, options: [.new]) { [weak self] _, _ in
            DispatchQueue.main.async {
                self?.handleTimeControlStatusChangedOnMain()
            }
        }

        periodicTimeObserver = player.addPeriodicTimeObserver(
            forInterval: CMTime(seconds: 0.25, preferredTimescale: 600),
            queue: .main
        ) { [weak self] _ in
            self?.refreshAnchorOnMain(errorMessage: nil, clearEnded: false)
        }

        let nc = NotificationCenter.default
        interruptionObserver = nc.addObserver(
            forName: AVAudioSession.interruptionNotification,
            object: AVAudioSession.sharedInstance(),
            queue: .main
        ) { [weak self] note in
            self?.handleInterruptionOnMain(note)
        }

        routeChangeObserver = nc.addObserver(
            forName: AVAudioSession.routeChangeNotification,
            object: AVAudioSession.sharedInstance(),
            queue: .main
        ) { [weak self] note in
            self?.handleRouteChangeOnMain(note)
        }

        mediaResetObserver = nc.addObserver(
            forName: AVAudioSession.mediaServicesWereResetNotification,
            object: AVAudioSession.sharedInstance(),
            queue: .main
        ) { [weak self] _ in
            guard let self else { return }
            self.sessionConfigured = false
            self.configureAudioSessionOnMain(activate: self.wantsPlay)
            self.pushNowPlayingOnMain(overridePlaying: nil, overridePositionSec: nil, overrideRate: nil)
        }

        registerRemoteCommandsOnMain()
    }

    private func configureAudioSessionOnMain(activate: Bool) {
        let session = AVAudioSession.sharedInstance()
        do {
            if !sessionConfigured || session.category != .playback {
                // 使用纯 .playback（不混音），确保退后台、锁屏、控制中心与 AirPods 正常接管播控。
                try session.setCategory(.playback, mode: .default, options: [])
                sessionConfigured = true
            }
            if activate {
                try session.setActive(true)
            }
        } catch {
            // 部分模拟器音频路由切换时会短暂报错，保持容错并继续允许播控流程。
        }
    }

    private func registerRemoteCommandsOnMain() {
        let center = MPRemoteCommandCenter.shared()

        center.playCommand.isEnabled = true
        center.playCommand.addTarget { [weak self] _ in
            self?.emitCommand(.commandPlay)
            return .success
        }

        center.pauseCommand.isEnabled = true
        center.pauseCommand.addTarget { [weak self] _ in
            self?.emitCommand(.commandPause)
            return .success
        }

        center.togglePlayPauseCommand.isEnabled = true
        center.togglePlayPauseCommand.addTarget { [weak self] _ in
            self?.emitCommand(.commandTogglePlayPause)
            return .success
        }

        center.nextTrackCommand.isEnabled = true
        center.nextTrackCommand.addTarget { [weak self] _ in
            if Thread.isMainThread {
                self?.beginTrackTransitionBackgroundTaskOnMain()
            } else {
                DispatchQueue.main.async {
                    self?.beginTrackTransitionBackgroundTaskOnMain()
                }
            }
            self?.emitCommand(.commandNext)
            return .success
        }

        center.previousTrackCommand.isEnabled = true
        center.previousTrackCommand.addTarget { [weak self] _ in
            if Thread.isMainThread {
                self?.beginTrackTransitionBackgroundTaskOnMain()
            } else {
                DispatchQueue.main.async {
                    self?.beginTrackTransitionBackgroundTaskOnMain()
                }
            }
            self?.emitCommand(.commandPrevious)
            return .success
        }

        center.changePlaybackPositionCommand.isEnabled = true
        center.changePlaybackPositionCommand.addTarget { [weak self] event in
            guard let posEvent = event as? MPChangePlaybackPositionCommandEvent else {
                return .commandFailed
            }
            self?.emitCommand(.commandSeek, position: secondsToDuration(max(0.0, posEvent.positionTime)))
            return .success
        }

        // 关闭多余快进/评分按钮，让锁屏与灵动岛保持干净的上一首 / 播放暂停 / 下一首与进度条布局。
        center.skipForwardCommand.isEnabled = false
        center.skipBackwardCommand.isEnabled = false
        center.seekForwardCommand.isEnabled = false
        center.seekBackwardCommand.isEnabled = false
        center.changePlaybackRateCommand.isEnabled = false
        center.ratingCommand.isEnabled = false
        center.likeCommand.isEnabled = false
        center.dislikeCommand.isEnabled = false
        center.bookmarkCommand.isEnabled = false
    }

    private func clearItemObserversOnMain() {
        itemStatusObs?.invalidate()
        itemStatusObs = nil
        itemDurationObs?.invalidate()
        itemDurationObs = nil
        let nc = NotificationCenter.default
        if let obs = itemEndObserver {
            nc.removeObserver(obs)
            itemEndObserver = nil
        }
        if let obs = itemFailObserver {
            nc.removeObserver(obs)
            itemFailObserver = nil
        }
    }

    private func beginTrackTransitionBackgroundTaskOnMain() {
        MainActor.assumeIsolated {
            let app = UIApplication.shared
            if transitionBgTaskID != .invalid {
                app.endBackgroundTask(transitionBgTaskID)
                transitionBgTaskID = .invalid
            }
            transitionBgTaskToken &+= 1
            let token = transitionBgTaskToken
            transitionGraceStopAllowed = true
            let taskID = app.beginBackgroundTask(withName: "TrackTransition") { [weak self] in
                DispatchQueue.main.async {
                    self?.endTrackTransitionBackgroundTaskOnMain(matchingToken: token)
                }
            }
            transitionBgTaskID = taskID
            if taskID != .invalid {
                DispatchQueue.main.asyncAfter(deadline: .now() + 25.0) { [weak self] in
                    self?.endTrackTransitionBackgroundTaskOnMain(matchingToken: token)
                }
            }
        }
    }

    private func endTrackTransitionBackgroundTaskOnMain(matchingToken: UInt64? = nil) {
        MainActor.assumeIsolated {
            if let matchingToken, transitionBgTaskToken != matchingToken {
                return
            }
            transitionGraceStopAllowed = false
            if transitionBgTaskID != .invalid {
                let taskID = transitionBgTaskID
                transitionBgTaskID = .invalid
                UIApplication.shared.endBackgroundTask(taskID)
            }
        }
    }

    private func startPlaybackOnMain() {
        player.volume = desiredVolume
        player.defaultRate = desiredSpeed
        player.play()
        if player.timeControlStatus == .playing && abs(player.rate - desiredSpeed) > 0.005 {
            player.rate = desiredSpeed
        }
    }

    private func interpolatedPositionMsLocked(_ s: StateAnchor, now: CFTimeInterval) -> Int64 {
        var pos = s.positionMs
        if s.playing && s.anchorMediaTime > 0 {
            let elapsed = max(0.0, now - s.anchorMediaTime)
            pos += Int64((elapsed * 1000.0 * Double(s.speed)).rounded())
            if s.durationMs > 0 && pos > s.durationMs {
                pos = s.durationMs
            }
        }
        return pos
    }

    private func handleTimeControlStatusChangedOnMain() {
        let isPlayingNow = player.timeControlStatus == .playing
        if isPlayingNow {
            endTrackTransitionBackgroundTaskOnMain()
        }
        refreshAnchorOnMain(errorMessage: nil, clearEnded: isPlayingNow)
        if isPlayingNow != lastNotifiedPlaying {
            lastNotifiedPlaying = isPlayingNow
            emitStateChanged(isPlayingNow)
        }
        pushNowPlayingOnMain(overridePlaying: nil, overridePositionSec: nil, overrideRate: nil)
    }

    private func handleInterruptionOnMain(_ note: Notification) {
        guard let info = note.userInfo,
              let rawType = info[AVAudioSessionInterruptionTypeKey] as? UInt,
              let type = AVAudioSession.InterruptionType(rawValue: rawType) else {
            return
        }
        switch type {
        case .began:
            let shouldRemember = wantsPlay || player.timeControlStatus == .playing || resumeAfterInterruption
            resumeAfterInterruption = shouldRemember
            wantsPlay = false
            player.pause()
            refreshAnchorOnMain(errorMessage: nil, clearEnded: false)
            pushNowPlayingOnMain(overridePlaying: false, overridePositionSec: nil, overrideRate: nil)
            if shouldRemember {
                interruptionPauseEchoCount += 1
                emitCommand(.commandPause)
            }
        case .ended:
            let shouldResume: Bool
            if let rawOpts = info[AVAudioSessionInterruptionOptionKey] as? UInt {
                shouldResume = AVAudioSession.InterruptionOptions(rawValue: rawOpts).contains(.shouldResume)
            } else {
                shouldResume = false
            }
            let wasPlaying = resumeAfterInterruption
            resumeAfterInterruption = false
            interruptionPauseEchoCount = 0
            if wasPlaying && shouldResume {
                configureAudioSessionOnMain(activate: true)
                emitCommand(.commandPlay)
            }
        @unknown default:
            break
        }
    }

    private func handleRouteChangeOnMain(_ note: Notification) {
        guard let info = note.userInfo,
              let rawReason = info[AVAudioSessionRouteChangeReasonKey] as? UInt,
              let reason = AVAudioSession.RouteChangeReason(rawValue: rawReason) else {
            return
        }
        if reason == .oldDeviceUnavailable {
            let wasActive = wantsPlay || player.timeControlStatus == .playing
            resumeAfterInterruption = false
            interruptionPauseEchoCount = 0
            if wasActive {
                wantsPlay = false
                player.pause()
                refreshAnchorOnMain(errorMessage: nil, clearEnded: false)
                pushNowPlayingOnMain(overridePlaying: false, overridePositionSec: nil, overrideRate: nil)
                emitCommand(.commandPause)
            }
        }
    }

    private func refreshAnchorOnMain(
        errorMessage: String?,
        clearEnded: Bool,
        markEnded: Bool = false,
        overridePosMs: Int64? = nil
    ) {
        let item = player.currentItem
        let status = player.timeControlStatus
        let isPlaying = status == .playing && !markEnded
        let isBuffering = status == .waitingToPlayAtSpecifiedRate && !markEnded

        let durMs: Int64
        if let item, let d = validSeconds(item.duration), d > 0 {
            durMs = Int64((d * 1000.0).rounded())
        } else {
            snapshotLock.lock()
            let prevDur = snapshot.durationMs
            snapshotLock.unlock()
            durMs = item == nil ? 0 : prevDur
        }

        let posMs: Int64
        if let overridePosMs {
            posMs = max(0, overridePosMs)
        } else if let pending = pendingSeekSeconds {
            posMs = max(0, Int64((pending * 1000.0).rounded()))
        } else if let s = validSeconds(player.currentTime()) {
            posMs = Int64((s * 1000.0).rounded())
        } else {
            posMs = 0
        }

        let effSpeed: Float = player.rate > 0 ? player.rate : max(0.5, desiredSpeed)

        snapshotLock.lock()
        if snapshotEpoch > appliedEpoch {
            snapshotLock.unlock()
            return
        }
        var nextErr = snapshot.error
        if let errorMessage, !errorMessage.isEmpty {
            nextErr = errorMessage
        } else if isPlaying || item?.status == .readyToPlay {
            nextErr = ""
        }
        let nextEnded: Bool
        if markEnded {
            nextEnded = true
        } else if clearEnded {
            nextEnded = false
        } else {
            nextEnded = snapshot.ended
        }
        snapshot = StateAnchor(
            playing: isPlaying,
            buffering: isBuffering,
            ended: nextEnded,
            positionMs: posMs,
            durationMs: durMs,
            speed: effSpeed,
            anchorMediaTime: CACurrentMediaTime(),
            error: nextErr
        )
        snapshotLock.unlock()
    }

    private func pushNowPlayingOnMain(
        overridePlaying: Bool?,
        overridePositionSec: Double?,
        overrideRate: Double?
    ) {
        guard currentMeta.hasMetadata else { return }

        var info: [String: Any] = [
            MPMediaItemPropertyTitle: currentMeta.title,
            MPMediaItemPropertyArtist: currentMeta.artist,
            MPMediaItemPropertyAlbumTitle: currentMeta.album,
            MPNowPlayingInfoPropertyDefaultPlaybackRate: 1.0,
        ]
        if let artwork = currentMeta.artwork {
            info[MPMediaItemPropertyArtwork] = artwork
        }

        var durationSec = currentMeta.durationSec
        if let item = player.currentItem, let liveDur = validSeconds(item.duration), liveDur > 0 {
            durationSec = liveDur
        }
        if durationSec > 0 {
            info[MPMediaItemPropertyPlaybackDuration] = durationSec
        }

        let posSec: Double
        if let overridePositionSec {
            posSec = max(0.0, overridePositionSec)
        } else if let pending = pendingSeekSeconds {
            posSec = max(0.0, pending)
        } else if let livePos = validSeconds(player.currentTime()) {
            posSec = livePos
        } else {
            posSec = 0.0
        }
        info[MPNowPlayingInfoPropertyElapsedPlaybackTime] = posSec

        let isPlaying = overridePlaying ?? (player.timeControlStatus == .playing || wantsPlay)
        let rate = overrideRate ?? Double(desiredSpeed)
        info[MPNowPlayingInfoPropertyPlaybackRate] = isPlaying ? max(0.5, rate) : 0.0

        MPNowPlayingInfoCenter.default().nowPlayingInfo = info
    }

    func openURL(_ rawURL: String) throws {
        guard let parsed = URL(string: rawURL), parsed.scheme != nil else {
            throw NSError(domain: "Iosmedia", code: -1, userInfo: [NSLocalizedDescriptionKey: "invalid audio URL: \(rawURL)"])
        }

        let now = CACurrentMediaTime()
        snapshotLock.lock()
        snapshotEpoch &+= 1
        let epoch = snapshotEpoch
        let curSpeed = snapshot.speed > 0 ? snapshot.speed : 1.0
        snapshot = StateAnchor(
            playing: false,
            buffering: true,
            ended: false,
            positionMs: 0,
            durationMs: 0,
            speed: curSpeed,
            anchorMediaTime: now,
            error: ""
        )
        snapshotLock.unlock()

        DispatchQueue.main.async { [weak self] in
            guard let self else { return }
            self.appliedEpoch = max(self.appliedEpoch, epoch)
            self.ensureSetupOnMain()
            self.configureAudioSessionOnMain(activate: true)
            self.clearItemObserversOnMain()

            self.generation &+= 1
            let gen = self.generation
            self.seekToken &+= 1
            self.pendingSeekSeconds = nil
            self.resumeAfterInterruption = false
            self.interruptionPauseEchoCount = 0
            self.transitionGraceStopAllowed = false

            let usePreciseTiming = parsed.isFileURL || parsed.pathExtension.lowercased() == "m3u8"
            let assetOptions: [String: Any]? = usePreciseTiming
                ? [AVURLAssetPreferPreciseDurationAndTimingKey: true]
                : nil
            let asset = AVURLAsset(url: parsed, options: assetOptions)
            let item = AVPlayerItem(asset: asset)
            item.audioTimePitchAlgorithm = .spectral

            self.itemStatusObs = item.observe(\.status, options: [.new]) { [weak self] observedItem, _ in
                DispatchQueue.main.async {
                    guard let self, self.generation == gen, self.player.currentItem === observedItem else { return }
                    switch observedItem.status {
                    case .readyToPlay:
                        self.player.volume = self.desiredVolume
                        self.player.defaultRate = self.desiredSpeed
                        if let seekSec = self.pendingSeekSeconds {
                            self.seekToken &+= 1
                            let tok = self.seekToken
                            let target = CMTime(seconds: seekSec, preferredTimescale: 600)
                            self.player.seek(to: target, toleranceBefore: .zero, toleranceAfter: .zero) { [weak self] _ in
                                DispatchQueue.main.async {
                                    guard let self, self.generation == gen, self.seekToken == tok else { return }
                                    self.pendingSeekSeconds = nil
                                    if self.wantsPlay {
                                        self.startPlaybackOnMain()
                                    }
                                    self.refreshAnchorOnMain(errorMessage: nil, clearEnded: true)
                                    self.pushNowPlayingOnMain(overridePlaying: nil, overridePositionSec: nil, overrideRate: nil)
                                }
                            }
                            self.refreshAnchorOnMain(errorMessage: nil, clearEnded: true)
                            self.pushNowPlayingOnMain(overridePlaying: nil, overridePositionSec: seekSec, overrideRate: nil)
                        } else {
                            if self.wantsPlay {
                                self.startPlaybackOnMain()
                            }
                            self.refreshAnchorOnMain(errorMessage: nil, clearEnded: true)
                            self.pushNowPlayingOnMain(overridePlaying: nil, overridePositionSec: nil, overrideRate: nil)
                        }
                    case .failed:
                        self.endTrackTransitionBackgroundTaskOnMain()
                        let msg = observedItem.error?.localizedDescription ?? "AVPlayer failed to load audio"
                        self.refreshAnchorOnMain(errorMessage: msg, clearEnded: false)
                    default:
                        break
                    }
                }
            }

            self.itemDurationObs = item.observe(\.duration, options: [.new]) { [weak self] observedItem, _ in
                DispatchQueue.main.async {
                    guard let self, self.generation == gen, self.player.currentItem === observedItem else { return }
                    self.refreshAnchorOnMain(errorMessage: nil, clearEnded: false)
                    self.pushNowPlayingOnMain(overridePlaying: nil, overridePositionSec: nil, overrideRate: nil)
                }
            }

            let nc = NotificationCenter.default
            self.itemEndObserver = nc.addObserver(
                forName: .AVPlayerItemDidPlayToEndTime,
                object: item,
                queue: .main
            ) { [weak self] note in
                guard let self, self.generation == gen,
                      let endedItem = note.object as? AVPlayerItem,
                      self.player.currentItem === endedItem else { return }
                self.beginTrackTransitionBackgroundTaskOnMain()
                self.wantsPlay = false
                self.refreshAnchorOnMain(errorMessage: nil, clearEnded: false, markEnded: true)
                self.pushNowPlayingOnMain(overridePlaying: false, overridePositionSec: nil, overrideRate: nil)
                self.emitEnded()
            }

            self.itemFailObserver = nc.addObserver(
                forName: .AVPlayerItemFailedToPlayToEndTime,
                object: item,
                queue: .main
            ) { [weak self] note in
                guard let self, self.generation == gen,
                      let failedItem = note.object as? AVPlayerItem,
                      self.player.currentItem === failedItem else { return }
                self.endTrackTransitionBackgroundTaskOnMain()
                let err = note.userInfo?[AVPlayerItemFailedToPlayToEndTimeErrorKey] as? Error
                let msg = err?.localizedDescription ?? "audio playback failed"
                self.refreshAnchorOnMain(errorMessage: msg, clearEnded: false)
            }

            self.player.replaceCurrentItem(with: item)
            self.player.volume = self.desiredVolume
            self.player.defaultRate = self.desiredSpeed

            self.snapshotLock.lock()
            if self.snapshotEpoch == self.appliedEpoch {
                self.snapshot = StateAnchor(
                    playing: false,
                    buffering: true,
                    ended: false,
                    positionMs: 0,
                    durationMs: 0,
                    speed: self.desiredSpeed,
                    anchorMediaTime: CACurrentMediaTime(),
                    error: ""
                )
            }
            self.snapshotLock.unlock()
        }
    }

    func play() {
        let now = CACurrentMediaTime()
        snapshotLock.lock()
        snapshotEpoch &+= 1
        let epoch = snapshotEpoch
        if !snapshot.playing {
            snapshot.buffering = true
        }
        snapshot.ended = false
        snapshot.anchorMediaTime = now
        snapshotLock.unlock()

        DispatchQueue.main.async { [weak self] in
            guard let self else { return }
            self.appliedEpoch = max(self.appliedEpoch, epoch)
            self.ensureSetupOnMain()
            self.configureAudioSessionOnMain(activate: true)
            self.wantsPlay = true
            self.resumeAfterInterruption = false
            self.interruptionPauseEchoCount = 0

            if self.pendingSeekSeconds != nil {
                self.player.volume = self.desiredVolume
                self.player.defaultRate = self.desiredSpeed
                self.refreshAnchorOnMain(errorMessage: nil, clearEnded: true)
                self.pushNowPlayingOnMain(overridePlaying: true, overridePositionSec: nil, overrideRate: Double(self.desiredSpeed))
                return
            }

            self.startPlaybackOnMain()
            self.refreshAnchorOnMain(errorMessage: nil, clearEnded: true)
            self.pushNowPlayingOnMain(overridePlaying: true, overridePositionSec: nil, overrideRate: Double(self.desiredSpeed))
        }
    }

    func pause() {
        let now = CACurrentMediaTime()
        snapshotLock.lock()
        snapshotEpoch &+= 1
        let epoch = snapshotEpoch
        let frozenPos = interpolatedPositionMsLocked(snapshot, now: now)
        snapshot.playing = false
        snapshot.buffering = false
        snapshot.positionMs = frozenPos
        snapshot.anchorMediaTime = now
        snapshotLock.unlock()

        DispatchQueue.main.async { [weak self] in
            guard let self else { return }
            self.appliedEpoch = max(self.appliedEpoch, epoch)
            self.wantsPlay = false
            if self.interruptionPauseEchoCount > 0 {
                self.interruptionPauseEchoCount -= 1
            } else {
                self.resumeAfterInterruption = false
                self.endTrackTransitionBackgroundTaskOnMain()
            }
            self.player.pause()
            self.refreshAnchorOnMain(errorMessage: nil, clearEnded: false)
            self.pushNowPlayingOnMain(overridePlaying: false, overridePositionSec: nil, overrideRate: nil)
        }
    }

    func stop() {
        snapshotLock.lock()
        snapshotEpoch &+= 1
        let epoch = snapshotEpoch
        snapshot = StateAnchor()
        snapshotLock.unlock()

        DispatchQueue.main.async { [weak self] in
            guard let self else { return }
            self.appliedEpoch = max(self.appliedEpoch, epoch)
            self.generation &+= 1
            self.seekToken &+= 1
            self.wantsPlay = false
            self.resumeAfterInterruption = false
            self.interruptionPauseEchoCount = 0
            self.pendingSeekSeconds = nil
            if self.transitionGraceStopAllowed {
                self.transitionGraceStopAllowed = false
            } else {
                self.endTrackTransitionBackgroundTaskOnMain()
            }
            self.clearItemObserversOnMain()
            self.player.pause()
            self.player.replaceCurrentItem(with: nil)

            self.snapshotLock.lock()
            if self.snapshotEpoch == self.appliedEpoch {
                self.snapshot = StateAnchor()
            }
            self.snapshotLock.unlock()

            self.pushNowPlayingOnMain(overridePlaying: false, overridePositionSec: 0, overrideRate: 0)
        }
    }

    func seek(_ position: Duration) {
        let targetSec = max(0.0, durationToSeconds(position))
        let targetMs = Int64((targetSec * 1000.0).rounded())
        let now = CACurrentMediaTime()
        snapshotLock.lock()
        snapshotEpoch &+= 1
        let epoch = snapshotEpoch
        snapshot.positionMs = targetMs
        snapshot.ended = false
        snapshot.anchorMediaTime = now
        snapshotLock.unlock()

        DispatchQueue.main.async { [weak self] in
            guard let self else { return }
            self.appliedEpoch = max(self.appliedEpoch, epoch)
            guard let item = self.player.currentItem else { return }
            let gen = self.generation
            self.pendingSeekSeconds = targetSec
            self.refreshAnchorOnMain(errorMessage: nil, clearEnded: true, overridePosMs: targetMs)
            self.pushNowPlayingOnMain(overridePlaying: nil, overridePositionSec: targetSec, overrideRate: nil)

            if item.status != .readyToPlay {
                return
            }
            self.seekToken &+= 1
            let tok = self.seekToken
            let cm = CMTime(seconds: targetSec, preferredTimescale: 600)
            self.player.seek(to: cm, toleranceBefore: .zero, toleranceAfter: .zero) { [weak self] _ in
                DispatchQueue.main.async {
                    guard let self, self.generation == gen, self.seekToken == tok else { return }
                    self.pendingSeekSeconds = nil
                    if self.wantsPlay && self.player.timeControlStatus != .playing {
                        self.startPlaybackOnMain()
                    }
                    if self.player.timeControlStatus == .playing {
                        self.endTrackTransitionBackgroundTaskOnMain()
                    }
                    self.refreshAnchorOnMain(errorMessage: nil, clearEnded: true)
                    self.pushNowPlayingOnMain(overridePlaying: nil, overridePositionSec: nil, overrideRate: nil)
                }
            }
        }
    }

    func setVolume(_ volume: Double) {
        let clamped = Float(clampDouble(volume, min: 0.0, max: 1.0))
        DispatchQueue.main.async { [weak self] in
            guard let self else { return }
            self.desiredVolume = clamped
            self.player.volume = clamped
        }
    }

    func setSpeed(_ speed: Double) {
        let clamped = Float(clampDouble(speed, min: 0.5, max: 2.0))
        DispatchQueue.main.async { [weak self] in
            guard let self else { return }
            self.desiredSpeed = clamped
            self.player.defaultRate = clamped
            // AVPlayer 在暂停态设置 rate 会意外起播，仅在播放中同步调整 rate。
            if self.wantsPlay && self.player.timeControlStatus == .playing {
                self.player.rate = clamped
            }
            self.refreshAnchorOnMain(errorMessage: nil, clearEnded: false)
            self.pushNowPlayingOnMain(overridePlaying: nil, overridePositionSec: nil, overrideRate: Double(clamped))
        }
    }

    func readState() -> PlaybackState {
        let now = CACurrentMediaTime()
        snapshotLock.lock()
        let s = snapshot
        let pos = interpolatedPositionMsLocked(s, now: now)
        snapshotLock.unlock()

        return PlaybackState(
            playing: s.playing,
            buffering: s.buffering,
            ended: s.ended,
            positionMs: pos,
            durationMs: s.durationMs,
            error: s.error
        )
    }

    func updateMetadata(
        title: String,
        artist: String,
        album: String,
        artwork: Data,
        duration: Duration,
        position: Duration,
        rate: Double,
        playing: Bool
    ) {
        // MyGo 传入的 Data 仅在本次调用期间有效，异步派发前必须深拷贝字节。
        let artworkCopy = artwork.isEmpty ? Data() : Data(artwork)
        let durSec = max(0.0, durationToSeconds(duration))
        let posSec = max(0.0, durationToSeconds(position))
        let safeRate = clampDouble(rate > 0 ? rate : 1.0, min: 0.5, max: 2.0)

        DispatchQueue.main.async { [weak self] in
            guard let self else { return }
            self.ensureSetupOnMain()
            var mpArtwork: MPMediaItemArtwork?
            if !artworkCopy.isEmpty, let image = UIImage(data: artworkCopy) {
                mpArtwork = MPMediaItemArtwork(boundsSize: image.size) { _ in image }
            }
            self.currentMeta = TrackMetadata(
                title: title,
                artist: artist,
                album: album,
                artwork: mpArtwork,
                durationSec: durSec,
                hasMetadata: true
            )
            self.pushNowPlayingOnMain(
                overridePlaying: playing,
                overridePositionSec: posSec,
                overrideRate: safeRate
            )
        }
    }

    func updatePlayback(playing: Bool, position: Duration, rate: Double) {
        let posSec = max(0.0, durationToSeconds(position))
        DispatchQueue.main.async { [weak self] in
            guard let self else { return }
            let rawRate = rate > 0 ? rate : Double(self.desiredSpeed)
            let safeRate = clampDouble(rawRate, min: 0.5, max: 2.0)
            self.pushNowPlayingOnMain(
                overridePlaying: playing,
                overridePositionSec: posSec,
                overrideRate: safeRate
            )
        }
    }

    func clearMetadata() {
        DispatchQueue.main.async { [weak self] in
            guard let self else { return }
            self.currentMeta = TrackMetadata()
            MPNowPlayingInfoCenter.default().nowPlayingInfo = nil
        }
    }

    func addCommandListener(_ cb: @escaping @Sendable (CommandType, Duration) -> Void) -> any Closer {
        let id = UUID()
        listenerLock.lock()
        commandListeners[id] = cb
        listenerLock.unlock()
        return NativeCloser { [weak self] in
            guard let self else { return }
            self.listenerLock.lock()
            self.commandListeners.removeValue(forKey: id)
            self.listenerLock.unlock()
        }
    }

    func addEndedListener(_ cb: @escaping @Sendable () -> Void) -> any Closer {
        let id = UUID()
        listenerLock.lock()
        endedListeners[id] = cb
        listenerLock.unlock()
        return NativeCloser { [weak self] in
            guard let self else { return }
            self.listenerLock.lock()
            self.endedListeners.removeValue(forKey: id)
            self.listenerLock.unlock()
        }
    }

    func addStateListener(_ cb: @escaping @Sendable (Bool) -> Void) -> any Closer {
        let id = UUID()
        listenerLock.lock()
        stateListeners[id] = cb
        listenerLock.unlock()
        return NativeCloser { [weak self] in
            guard let self else { return }
            self.listenerLock.lock()
            self.stateListeners.removeValue(forKey: id)
            self.listenerLock.unlock()
        }
    }

    private func emitCommand(_ cmd: CommandType, position: Duration = .zero) {
        listenerLock.lock()
        let listeners = Array(commandListeners.values)
        listenerLock.unlock()
        for cb in listeners {
            cb(cmd, position)
        }
    }

    private func emitEnded() {
        listenerLock.lock()
        let listeners = Array(endedListeners.values)
        listenerLock.unlock()
        for cb in listeners {
            cb()
        }
    }

    private func emitStateChanged(_ playing: Bool) {
        listenerLock.lock()
        let listeners = Array(stateListeners.values)
        listenerLock.unlock()
        for cb in listeners {
            cb(playing)
        }
    }
}

private final class IOSAudioEngine: AudioEngine {
    func openURL(url: String) throws { try IOSAudioHub.shared.openURL(url) }
    func play() { IOSAudioHub.shared.play() }
    func pause() { IOSAudioHub.shared.pause() }
    func stop() { IOSAudioHub.shared.stop() }
    func seek(position: Duration) { IOSAudioHub.shared.seek(position) }
    func setVolume(volume: Double) { IOSAudioHub.shared.setVolume(volume) }
    func setSpeed(speed: Double) { IOSAudioHub.shared.setSpeed(speed) }
    func state() -> PlaybackState { IOSAudioHub.shared.readState() }
    func updateMetadata(
        title: String,
        artist: String,
        album: String,
        artwork: Data,
        duration: Duration,
        position: Duration,
        rate: Double,
        playing: Bool
    ) {
        IOSAudioHub.shared.updateMetadata(
            title: title,
            artist: artist,
            album: album,
            artwork: artwork,
            duration: duration,
            position: position,
            rate: rate,
            playing: playing
        )
    }
    func updatePlayback(playing: Bool, position: Duration, rate: Double) {
        IOSAudioHub.shared.updatePlayback(playing: playing, position: position, rate: rate)
    }
    func clearMetadata() { IOSAudioHub.shared.clearMetadata() }
    func onCommand(cb: @escaping @Sendable (CommandType, Duration) -> Void) -> any Closer {
        IOSAudioHub.shared.addCommandListener(cb)
    }
    func onEnded(cb: @escaping @Sendable () -> Void) -> any Closer {
        IOSAudioHub.shared.addEndedListener(cb)
    }
    func onStateChanged(cb: @escaping @Sendable (Bool) -> Void) -> any Closer {
        IOSAudioHub.shared.addStateListener(cb)
    }
}

/// IOSVideoView 使用 AVPlayerLayer + 静音 AVPlayer 硬件解码 B 站原视频画轨。
/// 全程静音且不修改 AVAudioSession，避免干扰主音频播放与系统锁屏播控；
/// 视图由 MyGo Metal SurfaceWindow 放置在 UI 底层，播控与歌词叠绘在上方。
@MainActor
private final class IOSVideoView: UIView, VideoView {
    override class var layerClass: AnyClass { AVPlayerLayer.self }
    private var playerLayer: AVPlayerLayer { layer as! AVPlayerLayer }

    private struct VideoAnchor {
        var ready: Bool = false
        var playing: Bool = false
        var buffering: Bool = false
        var ended: Bool = false
        var positionMs: Int64 = 0
        var durationMs: Int64 = 0
        var rate: Float = 1.0
        var anchorMediaTime: CFTimeInterval = 0
        var error: String = ""
    }

    private let player: AVPlayer = {
        let p = AVPlayer()
        p.isMuted = true
        p.volume = 0
        p.actionAtItemEnd = .pause
        p.automaticallyWaitsToMinimizeStalling = true
        p.audiovisualBackgroundPlaybackPolicy = .pauses
        return p
    }()

    private var snapshot = VideoAnchor()
    private var generation: UInt64 = 0
    private var wantsPlay = false
    private var desiredRate: Float = 1.0
    private var pendingSeekSeconds: Double?
    private var closed = false

    private var playerTimeControlObs: NSKeyValueObservation?
    private var itemStatusObs: NSKeyValueObservation?
    private var itemDurationObs: NSKeyValueObservation?
    private var periodicTimeObserver: Any?
    private var itemEndObserver: NSObjectProtocol?
    private var itemFailObserver: NSObjectProtocol?

    override init(frame: CGRect) {
        super.init(frame: frame)
        backgroundColor = .black
        isOpaque = true
        isUserInteractionEnabled = false
        playerLayer.videoGravity = .resizeAspect
        playerLayer.player = player

        playerTimeControlObs = player.observe(\.timeControlStatus, options: [.new]) { [weak self] _, _ in
            DispatchQueue.main.async {
                MainActor.assumeIsolated {
                    self?.refreshAnchor(errorMessage: nil, clearEnded: false)
                }
            }
        }
        periodicTimeObserver = player.addPeriodicTimeObserver(
            forInterval: CMTime(seconds: 0.12, preferredTimescale: 600),
            queue: .main
        ) { [weak self] _ in
            MainActor.assumeIsolated {
                self?.refreshAnchor(errorMessage: nil, clearEnded: false)
            }
        }
    }

    required init?(coder: NSCoder) {
        fatalError("init(coder:) has not been implemented")
    }

    private func clearItemObservers() {
        itemStatusObs?.invalidate()
        itemStatusObs = nil
        itemDurationObs?.invalidate()
        itemDurationObs = nil
        let nc = NotificationCenter.default
        if let obs = itemEndObserver {
            nc.removeObserver(obs)
            itemEndObserver = nil
        }
        if let obs = itemFailObserver {
            nc.removeObserver(obs)
            itemFailObserver = nil
        }
    }

    private func refreshAnchor(
        errorMessage: String?,
        clearEnded: Bool,
        markEnded: Bool = false,
        overridePosMs: Int64? = nil
    ) {
        if closed { return }
        let item = player.currentItem
        let itemReady = item?.status == .readyToPlay
        let status = player.timeControlStatus
        let isPlaying = status == .playing && !markEnded
        let isBuffering = status == .waitingToPlayAtSpecifiedRate && !markEnded

        let durMs: Int64
        if let item, let d = validSeconds(item.duration), d > 0 {
            durMs = Int64((d * 1000.0).rounded())
        } else {
            durMs = item == nil ? 0 : snapshot.durationMs
        }

        let posMs: Int64
        if let overridePosMs {
            posMs = max(0, overridePosMs)
        } else if let pending = pendingSeekSeconds {
            posMs = max(0, Int64((pending * 1000.0).rounded()))
        } else if let s = validSeconds(player.currentTime()) {
            posMs = Int64((s * 1000.0).rounded())
        } else {
            posMs = 0
        }

        var nextErr = snapshot.error
        if let errorMessage, !errorMessage.isEmpty {
            nextErr = errorMessage
        } else if itemReady || isPlaying {
            nextErr = ""
        }

        let nextEnded: Bool
        if markEnded {
            nextEnded = true
        } else if clearEnded {
            nextEnded = false
        } else {
            nextEnded = snapshot.ended
        }

        let effRate = player.rate > 0 ? player.rate : max(0.5, desiredRate)
        snapshot = VideoAnchor(
            ready: item != nil && (itemReady || snapshot.ready),
            playing: isPlaying,
            buffering: isBuffering,
            ended: nextEnded,
            positionMs: posMs,
            durationMs: durMs,
            rate: effRate,
            anchorMediaTime: CACurrentMediaTime(),
            error: nextErr
        )
    }

    func openURL(url: String) throws {
        if closed { return }
        guard let parsed = URL(string: url), parsed.scheme != nil else {
            throw NSError(domain: "Iosmedia", code: -1, userInfo: [NSLocalizedDescriptionKey: "invalid video URL: \(url)"])
        }

        clearItemObservers()
        generation &+= 1
        let gen = generation
        pendingSeekSeconds = nil
        snapshot = VideoAnchor()

        let asset = AVURLAsset(url: parsed)
        let item = AVPlayerItem(asset: asset)

        itemStatusObs = item.observe(\.status, options: [.new]) { [weak self] observedItem, _ in
            DispatchQueue.main.async {
                MainActor.assumeIsolated {
                    guard let self, !self.closed, self.generation == gen, self.player.currentItem === observedItem else { return }
                    switch observedItem.status {
                    case .readyToPlay:
                        self.player.isMuted = true
                        self.player.volume = 0
                        self.player.defaultRate = self.desiredRate
                        if let seekSec = self.pendingSeekSeconds {
                            self.pendingSeekSeconds = nil
                            let target = CMTime(seconds: seekSec, preferredTimescale: 600)
                            let tol = CMTime(seconds: 0.05, preferredTimescale: 600)
                            self.player.seek(to: target, toleranceBefore: tol, toleranceAfter: tol) { [weak self] _ in
                                DispatchQueue.main.async {
                                    MainActor.assumeIsolated {
                                        guard let self, !self.closed, self.generation == gen else { return }
                                        self.refreshAnchor(errorMessage: nil, clearEnded: true)
                                    }
                                }
                            }
                        }
                        if self.wantsPlay {
                            self.player.play()
                            if self.player.rate > 0 && abs(self.player.rate - self.desiredRate) > 0.005 {
                                self.player.rate = self.desiredRate
                            }
                        }
                        self.refreshAnchor(errorMessage: nil, clearEnded: true)
                    case .failed:
                        let msg = observedItem.error?.localizedDescription ?? "AVPlayer failed to load video"
                        self.refreshAnchor(errorMessage: msg, clearEnded: false)
                    default:
                        break
                    }
                }
            }
        }

        itemDurationObs = item.observe(\.duration, options: [.new]) { [weak self] observedItem, _ in
            DispatchQueue.main.async {
                MainActor.assumeIsolated {
                    guard let self, !self.closed, self.generation == gen, self.player.currentItem === observedItem else { return }
                    self.refreshAnchor(errorMessage: nil, clearEnded: false)
                }
            }
        }

        let nc = NotificationCenter.default
        itemEndObserver = nc.addObserver(
            forName: .AVPlayerItemDidPlayToEndTime,
            object: item,
            queue: .main
        ) { [weak self] note in
            MainActor.assumeIsolated {
                guard let self, !self.closed, self.generation == gen,
                      let endedItem = note.object as? AVPlayerItem,
                      self.player.currentItem === endedItem else { return }
                self.wantsPlay = false
                self.refreshAnchor(errorMessage: nil, clearEnded: false, markEnded: true)
            }
        }

        itemFailObserver = nc.addObserver(
            forName: .AVPlayerItemFailedToPlayToEndTime,
            object: item,
            queue: .main
        ) { [weak self] note in
            MainActor.assumeIsolated {
                guard let self, !self.closed, self.generation == gen,
                      let failedItem = note.object as? AVPlayerItem,
                      self.player.currentItem === failedItem else { return }
                let err = note.userInfo?[AVPlayerItemFailedToPlayToEndTimeErrorKey] as? Error
                let msg = err?.localizedDescription ?? "video playback failed"
                self.refreshAnchor(errorMessage: msg, clearEnded: false)
            }
        }

        player.isMuted = true
        player.volume = 0
        player.defaultRate = desiredRate
        player.replaceCurrentItem(with: item)
        refreshAnchor(errorMessage: nil, clearEnded: true)
    }

    func play() {
        if closed { return }
        wantsPlay = true
        player.isMuted = true
        player.volume = 0
        player.defaultRate = desiredRate
        player.play()
        if player.timeControlStatus == .playing && abs(player.rate - desiredRate) > 0.005 {
            player.rate = desiredRate
        }
        refreshAnchor(errorMessage: nil, clearEnded: true)
    }

    func pause() {
        if closed { return }
        wantsPlay = false
        player.pause()
        refreshAnchor(errorMessage: nil, clearEnded: false)
    }

    func seek(position: Duration) {
        if closed { return }
        guard let item = player.currentItem else { return }
        let sec = max(0.0, durationToSeconds(position))
        let ms = Int64((sec * 1000.0).rounded())
        let gen = generation
        refreshAnchor(errorMessage: nil, clearEnded: true, overridePosMs: ms)

        if item.status != .readyToPlay {
            pendingSeekSeconds = sec
            return
        }
        pendingSeekSeconds = nil
        let target = CMTime(seconds: sec, preferredTimescale: 600)
        let tol = CMTime(seconds: 0.05, preferredTimescale: 600)
        player.seek(to: target, toleranceBefore: tol, toleranceAfter: tol) { [weak self] _ in
            DispatchQueue.main.async {
                MainActor.assumeIsolated {
                    guard let self, !self.closed, self.generation == gen else { return }
                    self.refreshAnchor(errorMessage: nil, clearEnded: true)
                }
            }
        }
    }

    func setRate(rate: Double) {
        if closed { return }
        let clamped = Float(clampDouble(rate, min: 0.5, max: 2.5))
        desiredRate = clamped
        player.defaultRate = clamped
        if wantsPlay && player.timeControlStatus == .playing {
            player.rate = clamped
        }
        refreshAnchor(errorMessage: nil, clearEnded: false)
    }

    func setMuted(muted: Bool) {
        if closed { return }
        player.isMuted = muted
        if muted {
            player.volume = 0
        }
    }

    func setVolume(volume: Double) {
        if closed { return }
        player.volume = Float(clampDouble(volume, min: 0.0, max: 1.0))
    }

    func state() -> VideoState {
        let s = snapshot
        var pos = s.positionMs
        if s.playing && s.anchorMediaTime > 0 {
            let elapsed = max(0.0, CACurrentMediaTime() - s.anchorMediaTime)
            pos += Int64((elapsed * 1000.0 * Double(s.rate)).rounded())
            if s.durationMs > 0 && pos > s.durationMs {
                pos = s.durationMs
            }
        }
        return VideoState(
            ready: s.ready,
            playing: s.playing,
            buffering: s.buffering,
            ended: s.ended,
            positionMs: pos,
            durationMs: s.durationMs,
            error: s.error
        )
    }

    func close() {
        if closed { return }
        closed = true
        generation &+= 1
        wantsPlay = false
        pendingSeekSeconds = nil
        clearItemObservers()
        playerTimeControlObs?.invalidate()
        playerTimeControlObs = nil
        if let obs = periodicTimeObserver {
            player.removeTimeObserver(obs)
            periodicTimeObserver = nil
        }
        player.pause()
        player.replaceCurrentItem(with: nil)
        playerLayer.player = nil
    }
}
