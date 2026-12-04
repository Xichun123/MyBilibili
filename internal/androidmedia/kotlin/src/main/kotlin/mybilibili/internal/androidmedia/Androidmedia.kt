package mybilibili.internal.androidmedia

import android.content.ComponentName
import android.content.Context
import android.graphics.Color
import android.os.Handler
import android.os.Looper
import android.os.SystemClock
import android.view.Gravity
import android.view.TextureView
import android.widget.FrameLayout
import androidx.annotation.OptIn
import androidx.media3.common.AudioAttributes
import androidx.media3.common.C
import androidx.media3.common.ForwardingPlayer
import androidx.media3.common.MediaItem
import androidx.media3.common.MediaMetadata
import androidx.media3.common.PlaybackException
import androidx.media3.common.PlaybackParameters
import androidx.media3.common.Player
import androidx.media3.common.VideoSize
import androidx.media3.common.util.UnstableApi
import androidx.media3.exoplayer.ExoPlayer
import androidx.media3.session.MediaController
import androidx.media3.session.SessionToken
import com.google.common.util.concurrent.ListenableFuture
import dev.mygo.Native
import dev.mygo.NativeCloser
import java.util.concurrent.CopyOnWriteArrayList
import kotlin.math.roundToInt
import kotlin.time.Duration
import kotlin.time.Duration.Companion.milliseconds

fun makeAudioEngine(): AudioEngine = AndroidAudioEngine()

fun makeVideoView(): VideoView = AndroidVideoView(Native.context)

/**
 * MediaHub 持有全局唯一的后台 ExoPlayer 与 MediaSession 代理，
 * 避免 Go 锁与 Android 主线程之间发生同步阻塞或死锁。
 */
@OptIn(UnstableApi::class)
internal object MediaHub {
    private val mainHandler = Handler(Looper.getMainLooper())

    private var exoPlayer: ExoPlayer? = null
    private var forwardingPlayer: MyBilibiliForwardingPlayer? = null
    private var controllerFuture: ListenableFuture<MediaController>? = null
    private var currentURL: String = ""
    private var currentMeta: MediaMetadata = MediaMetadata.EMPTY

    private val commandListeners = CopyOnWriteArrayList<(CommandType, Duration) -> Unit>()
    private val endedListeners = CopyOnWriteArrayList<() -> Unit>()
    private val stateListeners = CopyOnWriteArrayList<(Boolean) -> Unit>()

    @Volatile
    private var snapshot = StateAnchor(
        playing = false,
        buffering = false,
        ended = false,
        positionMs = 0L,
        durationMs = 0L,
        speed = 1.0f,
        anchorRealtimeMs = 0L,
        error = "",
    )

    private data class StateAnchor(
        val playing: Boolean,
        val buffering: Boolean,
        val ended: Boolean,
        val positionMs: Long,
        val durationMs: Long,
        val speed: Float,
        val anchorRealtimeMs: Long,
        val error: String,
    )

    private val ticker = object : Runnable {
        override fun run() {
            val p = exoPlayer ?: return
            refreshAnchor(p, "")
            if (p.isPlaying || p.playbackState == Player.STATE_BUFFERING) {
                mainHandler.postDelayed(this, 250L)
            }
        }
    }

    fun ensureForwardingPlayer(context: Context): ForwardingPlayer {
        val existing = forwardingPlayer
        if (existing != null) return existing
        val p = ensureExoPlayer(context)
        val fp = MyBilibiliForwardingPlayer(p)
        forwardingPlayer = fp
        return fp
    }

    private fun ensureExoPlayer(context: Context): ExoPlayer {
        val existing = exoPlayer
        if (existing != null) return existing

        val attrs = AudioAttributes.Builder()
            .setUsage(C.USAGE_MEDIA)
            .setContentType(C.AUDIO_CONTENT_TYPE_MUSIC)
            .build()

        val p = ExoPlayer.Builder(context.applicationContext)
            .setAudioAttributes(attrs, true)
            .setHandleAudioBecomingNoisy(true)
            .setWakeMode(C.WAKE_MODE_NETWORK)
            .build()

        p.addListener(object : Player.Listener {
            override fun onPlaybackStateChanged(playbackState: Int) {
                refreshAnchor(p, "")
                if (playbackState == Player.STATE_ENDED) {
                    for (cb in endedListeners) {
                        cb()
                    }
                }
                if (p.isPlaying || playbackState == Player.STATE_BUFFERING) {
                    mainHandler.removeCallbacks(ticker)
                    mainHandler.postDelayed(ticker, 250L)
                }
            }

            override fun onIsPlayingChanged(isPlaying: Boolean) {
                refreshAnchor(p, "")
                for (cb in stateListeners) {
                    cb(isPlaying)
                }
                if (isPlaying) {
                    mainHandler.removeCallbacks(ticker)
                    mainHandler.postDelayed(ticker, 250L)
                }
            }

            override fun onPlayWhenReadyChanged(playWhenReady: Boolean, reason: Int) {
                refreshAnchor(p, "")
                if (!playWhenReady && (
                        reason == Player.PLAY_WHEN_READY_CHANGE_REASON_AUDIO_FOCUS_LOSS ||
                        reason == Player.PLAY_WHEN_READY_CHANGE_REASON_AUDIO_BECOMING_NOISY ||
                        reason == Player.PLAY_WHEN_READY_CHANGE_REASON_REMOTE
                    )
                ) {
                    emitCommand(CommandType.COMMAND_PAUSE)
                }
            }

            override fun onPositionDiscontinuity(
                oldPosition: Player.PositionInfo,
                newPosition: Player.PositionInfo,
                reason: Int,
            ) {
                refreshAnchor(p, "")
            }

            override fun onPlaybackParametersChanged(playbackParameters: PlaybackParameters) {
                refreshAnchor(p, "")
            }

            override fun onPlayerError(error: PlaybackException) {
                refreshAnchor(p, error.localizedMessage ?: error.errorCodeName)
            }
        })

        exoPlayer = p
        ensureServiceBound(context.applicationContext)
        return p
    }

    private fun ensureServiceBound(appCtx: Context) {
        if (controllerFuture != null) return
        val token = SessionToken(appCtx, ComponentName(appCtx, PlaybackService::class.java))
        controllerFuture = MediaController.Builder(appCtx, token).buildAsync()
    }

    private fun refreshAnchor(p: ExoPlayer, err: String) {
        val dur = p.duration.let { if (it == C.TIME_UNSET || it < 0) 0L else it }
        val pos = p.currentPosition.coerceAtLeast(0L)
        val state = p.playbackState
        val prevErr = if (err.isNotEmpty()) err else if (state == Player.STATE_READY || p.isPlaying) "" else snapshot.error
        snapshot = StateAnchor(
            playing = p.isPlaying,
            buffering = state == Player.STATE_BUFFERING,
            ended = state == Player.STATE_ENDED,
            positionMs = pos,
            durationMs = dur,
            speed = p.playbackParameters.speed.coerceAtLeast(0.5f),
            anchorRealtimeMs = SystemClock.elapsedRealtime(),
            error = prevErr,
        )
    }

    fun readState(): PlaybackState {
        val s = snapshot
        var pos = s.positionMs
        if (s.playing && s.anchorRealtimeMs > 0L) {
            val elapsed = (SystemClock.elapsedRealtime() - s.anchorRealtimeMs).coerceAtLeast(0L)
            pos += (elapsed * s.speed).toLong()
            if (s.durationMs > 0L && pos > s.durationMs) {
                pos = s.durationMs
            }
        }
        return PlaybackState(
            playing = s.playing,
            buffering = s.buffering,
            ended = s.ended,
            positionMs = pos,
            durationMs = s.durationMs,
            error = s.error,
        )
    }

    fun openURL(url: String) {
        mainHandler.post {
            val ctx = Native.context
            val p = ensureExoPlayer(ctx)
            currentURL = url
            val item = MediaItem.Builder()
                .setMediaId(url)
                .setUri(url)
                .setMediaMetadata(currentMeta)
                .build()
            p.setMediaItem(item)
            p.prepare()
            refreshAnchor(p, "")
        }
    }

    fun play() {
        mainHandler.post {
            val p = ensureExoPlayer(Native.context)
            p.play()
            refreshAnchor(p, "")
        }
    }

    fun pause() {
        mainHandler.post {
            val p = exoPlayer ?: return@post
            p.pause()
            refreshAnchor(p, "")
        }
    }

    fun stop() {
        mainHandler.post {
            val p = exoPlayer ?: return@post
            p.stop()
            p.clearMediaItems()
            currentURL = ""
            refreshAnchor(p, "")
        }
    }

    fun seek(position: Duration) {
        val targetMs = position.inWholeMilliseconds.coerceAtLeast(0L)
        mainHandler.post {
            val p = exoPlayer ?: return@post
            p.seekTo(targetMs)
            refreshAnchor(p, "")
        }
    }

    fun setVolume(volume: Double) {
        val v = volume.toFloat().coerceIn(0f, 1f)
        mainHandler.post {
            val p = exoPlayer ?: return@post
            p.volume = v
        }
    }

    fun setSpeed(speed: Double) {
        val s = speed.toFloat().coerceIn(0.5f, 2.0f)
        mainHandler.post {
            val p = exoPlayer ?: return@post
            p.playbackParameters = PlaybackParameters(s, 1.0f)
            refreshAnchor(p, "")
        }
    }

    fun updateMetadata(title: String, artist: String, album: String, artwork: ByteArray, duration: Duration) {
        mainHandler.post {
            val builder = MediaMetadata.Builder()
                .setTitle(title)
                .setArtist(artist)
                .setAlbumTitle(album)
            if (artwork.isNotEmpty()) {
                builder.setArtworkData(artwork, MediaMetadata.PICTURE_TYPE_FRONT_COVER)
            }
            val meta = builder.build()
            currentMeta = meta
            forwardingPlayer?.updateOverrideMetadata(meta)
            val p = exoPlayer
            if (p != null && p.mediaItemCount > 0) {
                val cur = p.getMediaItemAt(0)
                val updated = cur.buildUpon().setMediaMetadata(meta).build()
                p.replaceMediaItem(0, updated)
            }
        }
    }

    fun clearMetadata() {
        mainHandler.post {
            currentMeta = MediaMetadata.EMPTY
            forwardingPlayer?.updateOverrideMetadata(MediaMetadata.EMPTY)
        }
    }

    fun addCommandListener(cb: (CommandType, Duration) -> Unit): AutoCloseable {
        commandListeners.add(cb)
        return NativeCloser { commandListeners.remove(cb) }
    }

    fun addEndedListener(cb: () -> Unit): AutoCloseable {
        endedListeners.add(cb)
        return NativeCloser { endedListeners.remove(cb) }
    }

    fun addStateListener(cb: (Boolean) -> Unit): AutoCloseable {
        stateListeners.add(cb)
        return NativeCloser { stateListeners.remove(cb) }
    }

    internal fun emitCommand(cmd: CommandType, pos: Duration = Duration.ZERO) {
        for (cb in commandListeners) {
            cb(cmd, pos)
        }
    }

    private class MyBilibiliForwardingPlayer(player: Player) : ForwardingPlayer(player) {
        private val listeners = CopyOnWriteArrayList<Player.Listener>()

        @Volatile
        private var overrideMeta: MediaMetadata? = null

        fun updateOverrideMetadata(meta: MediaMetadata) {
            overrideMeta = meta
            for (l in listeners) {
                l.onMediaMetadataChanged(meta)
            }
        }

        override fun addListener(listener: Player.Listener) {
            listeners.add(listener)
            super.addListener(listener)
        }

        override fun removeListener(listener: Player.Listener) {
            listeners.remove(listener)
            super.removeListener(listener)
        }

        override fun getMediaMetadata(): MediaMetadata {
            val custom = overrideMeta
            return if (custom != null && custom != MediaMetadata.EMPTY) custom else super.getMediaMetadata()
        }

        override fun getAvailableCommands(): Player.Commands {
            return super.getAvailableCommands().buildUpon()
                .addAll(
                    Player.COMMAND_PLAY_PAUSE,
                    Player.COMMAND_SEEK_IN_CURRENT_MEDIA_ITEM,
                    Player.COMMAND_SEEK_TO_NEXT,
                    Player.COMMAND_SEEK_TO_NEXT_MEDIA_ITEM,
                    Player.COMMAND_SEEK_TO_PREVIOUS,
                    Player.COMMAND_SEEK_TO_PREVIOUS_MEDIA_ITEM,
                    Player.COMMAND_GET_METADATA,
                )
                .build()
        }

        override fun isCommandAvailable(command: Int): Boolean {
            return when (command) {
                Player.COMMAND_PLAY_PAUSE,
                Player.COMMAND_SEEK_IN_CURRENT_MEDIA_ITEM,
                Player.COMMAND_SEEK_TO_NEXT,
                Player.COMMAND_SEEK_TO_NEXT_MEDIA_ITEM,
                Player.COMMAND_SEEK_TO_PREVIOUS,
                Player.COMMAND_SEEK_TO_PREVIOUS_MEDIA_ITEM,
                Player.COMMAND_GET_METADATA,
                -> true
                else -> super.isCommandAvailable(command)
            }
        }

        override fun play() {
            emitCommand(CommandType.COMMAND_PLAY)
        }

        override fun pause() {
            emitCommand(CommandType.COMMAND_PAUSE)
        }

        override fun seekTo(positionMs: Long) {
            emitCommand(CommandType.COMMAND_SEEK, positionMs.coerceAtLeast(0L).milliseconds)
        }

        override fun seekToNext() {
            emitCommand(CommandType.COMMAND_NEXT)
        }

        override fun seekToNextMediaItem() {
            emitCommand(CommandType.COMMAND_NEXT)
        }

        override fun seekToPrevious() {
            emitCommand(CommandType.COMMAND_PREVIOUS)
        }

        override fun seekToPreviousMediaItem() {
            emitCommand(CommandType.COMMAND_PREVIOUS)
        }
    }
}

private class AndroidAudioEngine : AudioEngine {
    override fun openURL(url: String) = MediaHub.openURL(url)
    override fun play() = MediaHub.play()
    override fun pause() = MediaHub.pause()
    override fun stop() = MediaHub.stop()
    override fun seek(position: Duration) = MediaHub.seek(position)
    override fun setVolume(volume: Double) = MediaHub.setVolume(volume)
    override fun setSpeed(speed: Double) = MediaHub.setSpeed(speed)
    override fun state(): PlaybackState = MediaHub.readState()
    override fun updateMetadata(title: String, artist: String, album: String, artwork: ByteArray, duration: Duration) =
        MediaHub.updateMetadata(title, artist, album, artwork, duration)
    override fun clearMetadata() = MediaHub.clearMetadata()
    override fun onCommand(cb: (CommandType, Duration) -> Unit): AutoCloseable = MediaHub.addCommandListener(cb)
    override fun onEnded(cb: () -> Unit): AutoCloseable = MediaHub.addEndedListener(cb)
    override fun onStateChanged(cb: (Boolean) -> Unit): AutoCloseable = MediaHub.addStateListener(cb)
}

/**
 * AndroidVideoView 使用 TextureView + 静音 ExoPlayer 硬件解码 B 站原视频画轨。
 * 使用 TextureView 而非 SurfaceView，以便 MyGo 的 OpenGL UI 层（播控、歌词、弹窗）无遮挡叠绘在其上方。
 */
@OptIn(UnstableApi::class)
private class AndroidVideoView(context: Context) : FrameLayout(context), VideoView {
    private val mainHandler = Handler(Looper.getMainLooper())
    private val textureView = TextureView(context)
    private var player: ExoPlayer? = null
    private var videoAspectRatio: Float = 16f / 9f
    private var closed = false

    @Volatile
    private var snapshot = VideoAnchor(
        ready = false,
        playing = false,
        buffering = false,
        ended = false,
        positionMs = 0L,
        durationMs = 0L,
        rate = 1.0f,
        anchorRealtimeMs = 0L,
        error = "",
    )

    private data class VideoAnchor(
        val ready: Boolean,
        val playing: Boolean,
        val buffering: Boolean,
        val ended: Boolean,
        val positionMs: Long,
        val durationMs: Long,
        val rate: Float,
        val anchorRealtimeMs: Long,
        val error: String,
    )

    private val ticker = object : Runnable {
        override fun run() {
            val p = player ?: return
            if (closed) return
            refreshAnchor(p, "")
            if (p.isPlaying || p.playbackState == Player.STATE_BUFFERING) {
                mainHandler.postDelayed(this, 120L)
            }
        }
    }

    init {
        setBackgroundColor(Color.BLACK)
        addView(
            textureView,
            LayoutParams(LayoutParams.MATCH_PARENT, LayoutParams.MATCH_PARENT, Gravity.CENTER),
        )
    }

    override fun onMeasure(widthMeasureSpec: Int, heightMeasureSpec: Int) {
        super.onMeasure(widthMeasureSpec, heightMeasureSpec)
        val availW = MeasureSpec.getSize(widthMeasureSpec)
        val availH = MeasureSpec.getSize(heightMeasureSpec)
        if (availW <= 0 || availH <= 0 || videoAspectRatio <= 0f) return

        val containerAspect = availW.toFloat() / availH.toFloat()
        val targetW: Int
        val targetH: Int
        if (containerAspect > videoAspectRatio) {
            targetH = availH
            targetW = (availH * videoAspectRatio).roundToInt().coerceAtLeast(1)
        } else {
            targetW = availW
            targetH = (availW / videoAspectRatio).roundToInt().coerceAtLeast(1)
        }
        textureView.measure(
            MeasureSpec.makeMeasureSpec(targetW, MeasureSpec.EXACTLY),
            MeasureSpec.makeMeasureSpec(targetH, MeasureSpec.EXACTLY),
        )
    }

    private fun ensurePlayer(): ExoPlayer {
        val existing = player
        if (existing != null) return existing

        // 画轨全程静音且绝不抢占主音频的 AudioFocus
        val p = ExoPlayer.Builder(context.applicationContext)
            .setAudioAttributes(AudioAttributes.DEFAULT, false)
            .build()
        p.volume = 0f
        p.setVideoTextureView(textureView)
        p.addListener(object : Player.Listener {
            override fun onVideoSizeChanged(videoSize: VideoSize) {
                if (videoSize.width > 0 && videoSize.height > 0) {
                    val ratio = (videoSize.width.toFloat() * videoSize.pixelWidthHeightRatio) / videoSize.height.toFloat()
                    if (ratio > 0.1f && ratio < 10f) {
                        videoAspectRatio = ratio
                        requestLayout()
                    }
                }
            }

            override fun onPlaybackStateChanged(playbackState: Int) {
                refreshAnchor(p, "")
                if (p.isPlaying || playbackState == Player.STATE_BUFFERING) {
                    mainHandler.removeCallbacks(ticker)
                    mainHandler.postDelayed(ticker, 120L)
                }
            }

            override fun onIsPlayingChanged(isPlaying: Boolean) {
                refreshAnchor(p, "")
                if (isPlaying) {
                    mainHandler.removeCallbacks(ticker)
                    mainHandler.postDelayed(ticker, 120L)
                }
            }

            override fun onPlayerError(error: PlaybackException) {
                refreshAnchor(p, error.localizedMessage ?: error.errorCodeName)
            }
        })
        player = p
        return p
    }

    private fun refreshAnchor(p: ExoPlayer, err: String) {
        val state = p.playbackState
        val ready = state == Player.STATE_READY || state == Player.STATE_ENDED || snapshot.ready
        val dur = p.duration.let { if (it == C.TIME_UNSET || it < 0) 0L else it }
        val pos = p.currentPosition.coerceAtLeast(0L)
        val prevErr = if (err.isNotEmpty()) err else if (state == Player.STATE_READY || p.isPlaying) "" else snapshot.error
        snapshot = VideoAnchor(
            ready = ready && state != Player.STATE_IDLE,
            playing = p.isPlaying,
            buffering = state == Player.STATE_BUFFERING,
            ended = state == Player.STATE_ENDED,
            positionMs = pos,
            durationMs = dur,
            rate = p.playbackParameters.speed.coerceAtLeast(0.5f),
            anchorRealtimeMs = SystemClock.elapsedRealtime(),
            error = prevErr,
        )
    }

    override fun openURL(url: String) {
        if (closed) return
        val p = ensurePlayer()
        p.volume = 0f
        p.setMediaItem(MediaItem.fromUri(url))
        p.prepare()
        refreshAnchor(p, "")
    }

    override fun play() {
        if (closed) return
        val p = player ?: return
        p.play()
        refreshAnchor(p, "")
    }

    override fun pause() {
        if (closed) return
        val p = player ?: return
        p.pause()
        refreshAnchor(p, "")
    }

    override fun seek(position: Duration) {
        if (closed) return
        val p = player ?: return
        p.seekTo(position.inWholeMilliseconds.coerceAtLeast(0L))
        refreshAnchor(p, "")
    }

    override fun setRate(rate: Double) {
        if (closed) return
        val p = player ?: return
        val r = rate.toFloat().coerceIn(0.5f, 2.5f)
        p.playbackParameters = PlaybackParameters(r, 1.0f)
        refreshAnchor(p, "")
    }

    override fun setMuted(muted: Boolean) {
        if (closed) return
        player?.volume = if (muted) 0f else 1f
    }

    override fun setVolume(volume: Double) {
        if (closed) return
        player?.volume = volume.toFloat().coerceIn(0f, 1f)
    }

    override fun state(): VideoState {
        val s = snapshot
        var pos = s.positionMs
        if (s.playing && s.anchorRealtimeMs > 0L) {
            val elapsed = (SystemClock.elapsedRealtime() - s.anchorRealtimeMs).coerceAtLeast(0L)
            pos += (elapsed * s.rate).toLong()
            if (s.durationMs > 0L && pos > s.durationMs) {
                pos = s.durationMs
            }
        }
        return VideoState(
            ready = s.ready,
            playing = s.playing,
            buffering = s.buffering,
            ended = s.ended,
            positionMs = pos,
            durationMs = s.durationMs,
            error = s.error,
        )
    }

    override fun close() {
        if (closed) return
        closed = true
        mainHandler.removeCallbacks(ticker)
        player?.clearVideoTextureView(textureView)
        player?.release()
        player = null
    }
}
