package com.croutoncreations.redline

import android.Manifest
import android.content.pm.PackageManager
import androidx.activity.compose.BackHandler
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.camera.core.CameraSelector
import androidx.camera.core.ImageAnalysis
import androidx.camera.core.ImageProxy
import androidx.camera.lifecycle.ProcessCameraProvider
import androidx.camera.view.PreviewView
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.compose.ui.viewinterop.AndroidView
import androidx.core.content.ContextCompat
import androidx.lifecycle.compose.LocalLifecycleOwner
import com.google.mlkit.vision.barcode.BarcodeScanning
import com.google.mlkit.vision.barcode.common.Barcode
import com.google.mlkit.vision.common.InputImage
import java.util.concurrent.Executors

@Composable
internal fun HelpLinks() {
    val uri = androidx.compose.ui.platform.LocalUriHandler.current
    val context = LocalContext.current
    fun open(page: String) {
        try {
            uri.openUri("https://croutonhq.com/redline/$page")
        } catch (_: IllegalArgumentException) {
            android.widget.Toast.makeText(context, "No browser available. Visit croutonhq.com/redline/$page", android.widget.Toast.LENGTH_LONG).show()
        }
    }
    Row {
        TextButton(onClick = { open("privacy") }) { Text("Privacy policy", color = TextPrimary) }
        TextButton(onClick = { open("support") }) { Text("Support", color = TextPrimary) }
    }
}

@Composable
fun PairingScreen(state: PairingUiState, onExplore: () -> Unit, onHosted: (() -> Unit)?, onScanned: (String) -> Unit) {
    val context = LocalContext.current
    var scanning by remember { mutableStateOf(false) }
    var paste by remember { mutableStateOf(false) }
    // Never save a pairing credential to the activity state bundle.
    var code by remember { mutableStateOf("") }
    var cameraError by remember { mutableStateOf(false) }
    val requestCamera = rememberLauncherForActivityResult(ActivityResultContracts.RequestPermission()) {
        scanning = it
        cameraError = !it
    }
    BackHandler(scanning || paste) {
        scanning = false
        paste = false
        code = ""
    }
    Surface(color = Background, modifier = Modifier.fillMaxSize()) {
        Column(
            Modifier.fillMaxSize().imePadding().verticalScroll(rememberScrollState()).padding(24.dp),
            horizontalAlignment = Alignment.CenterHorizontally,
            verticalArrangement = Arrangement.Center,
        ) {
            Column(Modifier.widthIn(max = 480.dp), verticalArrangement = Arrangement.spacedBy(16.dp)) {
                Row(verticalAlignment = Alignment.CenterVertically) {
                    Image(painterResource(R.drawable.redline_mark), null, Modifier.height(28.dp))
                    Text("  REDLINE", color = Accent, fontWeight = FontWeight.Black, letterSpacing = 3.sp)
                }
                Text("Your AI quota.\nWithin reach.", color = TextPrimary, fontSize = 36.sp,
                    lineHeight = 40.sp, fontWeight = FontWeight.Bold)
                Text("Check your remaining capacity, manage the queue and follow your agents from anywhere.",
                    color = TextMuted, fontSize = 17.sp, lineHeight = 24.sp)
                Column(Modifier.fillMaxWidth().background(Panel, RoundedCornerShape(16.dp)).padding(18.dp),
                    verticalArrangement = Arrangement.spacedBy(10.dp)) {
                    Text("Pair with your computer", color = TextPrimary, fontWeight = FontWeight.Bold, fontSize = 18.sp)
                    Text("On your computer, choose Pair a Device in Redline or run redline pair --qr. Scan the code here.",
                        color = TextMuted)
                    when {
                        state.working -> Text("Connecting securely…", color = TextPrimary)
                        scanning -> {
                            Box(Modifier.fillMaxWidth().height(280.dp).clip(RoundedCornerShape(12.dp))) {
                                QrScanner(onFailure = { scanning = false; cameraError = true }) { raw ->
                                    if (scanning) {
                                        scanning = false
                                        onScanned(raw)
                                    }
                                }
                            }
                            TextButton(onClick = { scanning = false }) { Text("Cancel", color = TextPrimary) }
                        }
                        else -> {
                            Button(onClick = {
                                cameraError = false
                                paste = false
                                code = ""
                                if (ContextCompat.checkSelfPermission(context, Manifest.permission.CAMERA) ==
                                    PackageManager.PERMISSION_GRANTED) scanning = true
                                else requestCamera.launch(Manifest.permission.CAMERA)
                            }, modifier = Modifier.fillMaxWidth(), colors = ButtonDefaults.buttonColors(containerColor = Accent)) {
                                Text("Scan pairing code", color = Background, fontWeight = FontWeight.Bold)
                            }
                            if (cameraError) Text("Camera unavailable. Check camera access in Android Settings or paste a pairing URL.", color = Warn)
                            TextButton(onClick = { paste = !paste; code = "" }) {
                                Text(if (paste) "Cancel paste" else "Paste a pairing code", color = TextPrimary)
                            }
                            if (paste) {
                                OutlinedTextField(code, { code = it }, singleLine = true, modifier = Modifier.fillMaxWidth(),
                                    label = { Text("Pairing URL", color = TextMuted) },
                                    textStyle = TextStyle(color = TextPrimary),
                                    visualTransformation = PasswordVisualTransformation(),
                                    keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Password))
                                TextButton(enabled = code.isNotBlank(), onClick = {
                                    val raw = code.trim()
                                    code = ""
                                    onScanned(raw)
                                }) { Text("Pair this device", color = if (code.isBlank()) TextMuted else Accent) }
                            }
                        }
                    }
                    state.error?.let { Text(it, color = Danger) }
                }
                if (!scanning && !state.working) {
                    OutlinedButton(onClick = onExplore, modifier = Modifier.fillMaxWidth()) {
                        Text("Explore demo", color = TextPrimary, fontWeight = FontWeight.Bold)
                    }
                    Text("Try sample accounts and jobs offline. No computer or account needed.", color = TextMuted)
                    if (onHosted != null) {
                        TextButton(onClick = onHosted) { Text("Connect to hosted demo", color = TextPrimary) }
                        Text("Try a temporary computer over the relay for up to 10 minutes. If busy, the offline demo opens instead. Use sample data only.", color = TextMuted)
                    }
                }
                HelpLinks()
            }
        }
    }
}

/**
 * A camera preview that reports QR codes as it sees them.
 *
 * The same code is reported on many consecutive frames; de-duplication is the
 * view model's job, since only it knows whether a redemption is already in
 * flight.
 */
@Composable
private fun QrScanner(onFailure: () -> Unit, onScanned: (String) -> Unit) {
    val lifecycleOwner = LocalLifecycleOwner.current
    val executor = remember { Executors.newSingleThreadExecutor() }
    val failures = remember { java.util.concurrent.atomic.AtomicInteger() }
    val scanner = remember {
        BarcodeScanning.getClient(
            com.google.mlkit.vision.barcode.BarcodeScannerOptions.Builder()
                .setBarcodeFormats(Barcode.FORMAT_QR_CODE)
                .build(),
        )
    }

    var boundProvider by remember { mutableStateOf<ProcessCameraProvider?>(null) }
    DisposableEffect(Unit) {
        onDispose {
            boundProvider?.unbindAll()
            executor.execute { scanner.close() }
            executor.shutdown()
        }
    }

    AndroidView(
        modifier = Modifier.fillMaxSize(),
        factory = { viewContext ->
            val previewView = PreviewView(viewContext)
            val providerFuture = ProcessCameraProvider.getInstance(viewContext)
            providerFuture.addListener({
                if (executor.isShutdown) return@addListener
                try {
                    val provider = providerFuture.get()
                    boundProvider = provider
                    val preview = androidx.camera.core.Preview.Builder().build().also {
                        it.setSurfaceProvider(previewView.surfaceProvider)
                    }
                    val analysis = ImageAnalysis.Builder()
                        .setBackpressureStrategy(ImageAnalysis.STRATEGY_KEEP_ONLY_LATEST)
                        .build()
                    analysis.setAnalyzer(executor) { image ->
                        scanFrame(image, scanner, { if (!executor.isShutdown) onScanned(it) },
                            { if (!executor.isShutdown && failures.incrementAndGet() == 5) onFailure() },
                            { failures.set(0) })
                    }
                    provider.unbindAll()
                    provider.bindToLifecycle(
                        lifecycleOwner,
                        CameraSelector.DEFAULT_BACK_CAMERA,
                        preview,
                        analysis,
                    )
                } catch (_: Exception) {
                    onFailure()
                }
            }, ContextCompat.getMainExecutor(viewContext))
            previewView
        },
    )
}

@androidx.annotation.OptIn(androidx.camera.core.ExperimentalGetImage::class)
private fun scanFrame(
    proxy: ImageProxy,
    scanner: com.google.mlkit.vision.barcode.BarcodeScanner,
    onScanned: (String) -> Unit,
    onFailure: () -> Unit,
    onFrame: () -> Unit,
) {
    val media = proxy.image
    if (media == null) {
        proxy.close()
        return
    }
    val task = try {
        scanner.process(InputImage.fromMediaImage(media, proxy.imageInfo.rotationDegrees))
    } catch (_: RuntimeException) {
        proxy.close()
        android.os.Handler(android.os.Looper.getMainLooper()).post { onFailure() }
        return
    }
    task.addOnSuccessListener { barcodes ->
            onFrame()
            barcodes.firstNotNullOfOrNull { it.rawValue }?.let(onScanned)
        }
        .addOnFailureListener { onFailure() }
        // The frame must be closed whatever happens, or the camera stalls once
        // the buffer fills.
        .addOnCompleteListener { proxy.close() }
}
