package org.teskatl.app.ui.pairing

import android.util.Log
import androidx.camera.core.CameraSelector
import androidx.camera.core.ImageAnalysis
import androidx.camera.core.ImageProxy
import androidx.camera.core.Preview
import androidx.camera.lifecycle.ProcessCameraProvider
import androidx.camera.view.PreviewView
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.remember
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.viewinterop.AndroidView
import androidx.core.content.ContextCompat
import androidx.lifecycle.compose.LocalLifecycleOwner
import com.google.zxing.BarcodeFormat
import com.google.zxing.BinaryBitmap
import com.google.zxing.DecodeHintType
import com.google.zxing.MultiFormatReader
import com.google.zxing.PlanarYUVLuminanceSource
import com.google.zxing.common.HybridBinarizer
import java.util.concurrent.ExecutorService
import java.util.concurrent.Executors
import java.util.concurrent.atomic.AtomicBoolean

// QrScanner affiche la caméra dans le cadre de visée et appelle onCode au
// premier QR code lu. CameraX et ZXing, sans services Google.
@Composable
fun QrScanner(modifier: Modifier, onCode: (String) -> Unit) {
    val context = LocalContext.current
    val owner = LocalLifecycleOwner.current
    val done = remember { AtomicBoolean(false) }
    val reader = remember {
        MultiFormatReader().apply {
            setHints(mapOf(DecodeHintType.POSSIBLE_FORMATS to listOf(BarcodeFormat.QR_CODE), DecodeHintType.TRY_HARDER to true))
        }
    }
    val view = remember { PreviewView(context).apply { scaleType = PreviewView.ScaleType.FILL_CENTER } }
    DisposableEffect(owner) {
        // L'exécuteur appartient à ce passage de l'effet : un changement de
        // cycle de vie en crée un neuf, au lieu de réutiliser un arrêté.
        val session = ScanSession()
        val future = ProcessCameraProvider.getInstance(context)
        val preview = Preview.Builder().build().also { it.surfaceProvider = view.surfaceProvider }
        val analysis = ImageAnalysis.Builder().setBackpressureStrategy(ImageAnalysis.STRATEGY_KEEP_ONLY_LATEST).build()
        analysis.setAnalyzer(session.executor) { image ->
            decode(image, reader)?.let {
                if (done.compareAndSet(false, true)) ContextCompat.getMainExecutor(context).execute { onCode(it) }
            }
        }
        future.addListener({
            session.bind {
                try {
                    future.get().bindToLifecycle(owner, CameraSelector.DEFAULT_BACK_CAMERA, preview, analysis)
                } catch (e: Exception) {
                    Log.w("teskatl", "caméra indisponible", e)
                }
            }
        }, ContextCompat.getMainExecutor(context))
        onDispose {
            analysis.clearAnalyzer()
            if (future.isDone) runCatching { future.get().unbind(preview, analysis) }
            session.close()
        }
    }
    CameraFrame(modifier) {
        AndroidView({ view }, Modifier.fillMaxSize())
    }
}

// Un passage de l'effet de la caméra : son exécuteur d'analyse, et la
// liaison de la caméra, refusée une fois le passage terminé (le fournisseur
// peut répondre après).
internal class ScanSession {
    val executor: ExecutorService = Executors.newSingleThreadExecutor()
    private var closed = false

    // Exécute [block] si le passage est encore ouvert ; à appeler sur le fil principal.
    fun bind(block: () -> Unit): Boolean {
        if (closed) return false
        block()
        return true
    }

    fun close() {
        closed = true
        executor.shutdown()
    }
}

private fun decode(image: ImageProxy, reader: MultiFormatReader): String? {
    image.use {
        val plane = it.planes[0]
        val buf = plane.buffer
        val data = ByteArray(buf.remaining()).also { b -> buf.get(b) }
        val source = PlanarYUVLuminanceSource(data, plane.rowStride, it.height, 0, 0, it.width, it.height, false)
        return try {
            reader.decodeWithState(BinaryBitmap(HybridBinarizer(source))).text
        } catch (_: Exception) {
            null
        } finally {
            reader.reset()
        }
    }
}
