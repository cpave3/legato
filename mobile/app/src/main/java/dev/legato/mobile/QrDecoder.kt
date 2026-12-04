package dev.legato.mobile

import com.google.zxing.BarcodeFormat
import com.google.zxing.BinaryBitmap
import com.google.zxing.DecodeHintType
import com.google.zxing.LuminanceSource
import com.google.zxing.NotFoundException
import com.google.zxing.ChecksumException
import com.google.zxing.FormatException
import com.google.zxing.PlanarYUVLuminanceSource
import com.google.zxing.common.HybridBinarizer
import com.google.zxing.qrcode.QRCodeReader

// QrDecoder reads a QR code from a camera frame's luma (Y) plane, with ZXing:
// on the device, without Google Play services. A code drawn light on dark,
// as legato pair prints it in a terminal, is read too.
object QrDecoder {
    private val hints = mapOf(
        DecodeHintType.POSSIBLE_FORMATS to listOf(BarcodeFormat.QR_CODE),
        DecodeHintType.TRY_HARDER to true,
    )

    // The text of the QR code in the frame, or null. rowStride is the bytes
    // of a row, which can be more than width.
    fun decode(luma: ByteArray, rowStride: Int, width: Int, height: Int): String? {
        val source = PlanarYUVLuminanceSource(luma, rowStride, height, 0, 0, width, height, false)
        return read(source) ?: read(source.invert())
    }

    private fun read(source: LuminanceSource): String? = try {
        QRCodeReader().decode(BinaryBitmap(HybridBinarizer(source)), hints).text
    // codeeval-ignore lost-errors/error-to-success: no code in this frame is the usual answer; the camera sends the next
    } catch (_: NotFoundException) {
        null
    // codeeval-ignore lost-errors/error-to-success: a code misread in this frame is read again from the next
    } catch (_: ChecksumException) {
        null
    // codeeval-ignore lost-errors/error-to-success: a code misread in this frame is read again from the next
    } catch (_: FormatException) {
        null
    }
}
