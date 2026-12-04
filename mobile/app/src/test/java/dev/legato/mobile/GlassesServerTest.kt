package dev.legato.mobile

import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import java.io.IOException
import java.net.InetAddress
import java.net.ServerSocket
import java.net.Socket
import java.util.concurrent.CopyOnWriteArrayList
import java.util.concurrent.LinkedBlockingQueue
import java.util.concurrent.TimeUnit

class GlassesServerTest {
    private val seen = CopyOnWriteArrayList<GlassesRequest>()
    private val servers = mutableListOf<GlassesServer>()

    private fun server(readTimeoutMs: Int = 2_000, maxBody: Int = 8 shl 20): GlassesServer =
        GlassesServer(
            handler = { request ->
                seen += request
                GlassesResponse(200, mapOf("Content-Type" to "text/plain", "Connection" to "close"), "got ${request.body.size}".toByteArray())
            },
            refusal = { status, message -> GlassesResponse(status, mapOf("X-Refused" to "yes"), message.toByteArray()) },
            port = 0,
            readTimeoutMs = readTimeoutMs,
            maxBody = maxBody,
        ).also { it.start(); servers += it }

    @After
    fun stop() = servers.forEach { it.stop() }

    @Test
    fun `says when it stops listening without being stopped`() {
        val lost = LinkedBlockingQueue<IOException>()
        val server = GlassesServer(handler = { GlassesResponse(200, emptyMap(), ByteArray(0)) }, port = 0, onLost = { lost += it })
            .also { it.start(); servers += it }
        // The listening socket failing under it, as when the system takes it away.
        (GlassesServer::class.java.getDeclaredField("socket").apply { isAccessible = true }.get(server) as ServerSocket).close()
        assertNotNull(lost.poll(2, TimeUnit.SECONDS))
    }

    @Test
    fun `a stop is not a lost link`() {
        val lost = LinkedBlockingQueue<IOException>()
        val server = GlassesServer(handler = { GlassesResponse(200, emptyMap(), ByteArray(0)) }, port = 0, onLost = { lost += it })
        server.start()
        server.stop()
        assertNull(lost.poll(300, TimeUnit.MILLISECONDS))
    }

    // Writes the parts with a pause between them and reads the whole answer.
    private fun exchange(server: GlassesServer, vararg parts: ByteArray, pauseMs: Long = 50): String =
        Socket(InetAddress.getLoopbackAddress(), server.boundPort).use { socket ->
            socket.soTimeout = 5_000
            val out = socket.getOutputStream()
            try {
                for (part in parts) {
                    out.write(part)
                    out.flush()
                    Thread.sleep(pauseMs)
                }
            // codeeval-ignore lost-errors/empty-handler: the server may answer and close before every part is sent; the answer is what is checked
            } catch (cause: IOException) {
                // The server may answer and close before every part is sent.
            }
            socket.getInputStream().readBytes().toString(Charsets.ISO_8859_1)
        }

    private fun status(answer: String) = answer.substringBefore("\r\n").split(" ").getOrNull(1)?.toInt()

    @Test
    fun `reads a body sent in several writes, and answers once, closing the connection`() {
        val server = server()
        val body = "{\"content\":\"" + "x".repeat(100_000) + "\"}"
        val bytes = body.toByteArray()
        val head = "POST /v1/x HTTP/1.1\r\nHost: 127.0.0.1\r\nAuthorization: Bearer C\r\nContent-Type: application/json\r\nContent-Length: ${bytes.size}\r\n\r\n"

        val answer = exchange(server, head.toByteArray().copyOfRange(0, 20), head.toByteArray().copyOfRange(20, head.length), bytes.copyOfRange(0, 7), bytes.copyOfRange(7, bytes.size))

        assertEquals(200, status(answer))
        assertTrue(answer, answer.contains("\r\nConnection: close\r\n"))
        assertTrue(answer, answer.contains("\r\nContent-Length: ${"got ${bytes.size}".length}\r\n"))
        assertTrue(answer, answer.endsWith("\r\n\r\ngot ${bytes.size}"))
        val request = seen.single()
        assertEquals("POST", request.method)
        assertEquals("/v1/x", request.target)
        assertEquals("Bearer C", request.headers["authorization"])
        assertEquals("application/json", request.headers["content-type"])
        assertEquals(body, request.body.toString(Charsets.UTF_8))
    }

    @Test
    fun `reads a request with no body`() {
        val answer = exchange(server(), "GET /v1/instances HTTP/1.1\r\nHost: x\r\n\r\n".toByteArray())

        assertEquals(200, status(answer))
        assertEquals(0, seen.single().body.size)
    }

    @Test
    fun `refuses a POST without a Content-Length, or with one it can't read`() {
        val server = server()

        val missing = exchange(server, "POST /v1/x HTTP/1.1\r\nHost: x\r\n\r\n{}".toByteArray())
        val chunked = exchange(server, "POST /v1/x HTTP/1.1\r\nTransfer-Encoding: chunked\r\n\r\n2\r\n{}\r\n0\r\n\r\n".toByteArray())
        val garbled = exchange(server, "POST /v1/x HTTP/1.1\r\nContent-Length: two\r\n\r\n{}".toByteArray())

        assertEquals(411, status(missing))
        assertTrue(missing.contains("X-Refused: yes"))
        assertEquals(411, status(chunked))
        assertEquals(400, status(garbled))
        assertEquals(emptyList<GlassesRequest>(), seen)
    }

    @Test
    fun `refuses a body over the limit without reading it`() {
        val server = server(maxBody = 1_000)

        val answer = exchange(server, "POST /v1/x HTTP/1.1\r\nContent-Length: 1001\r\n\r\n".toByteArray(), ByteArray(1001))

        assertEquals(413, status(answer))
        assertEquals(emptyList<GlassesRequest>(), seen)
    }

    @Test
    fun `refuses a head over 8 KiB`() {
        val answer = exchange(server(), ("GET /v1/instances HTTP/1.1\r\nX-Long: " + "a".repeat(9_000) + "\r\n\r\n").toByteArray())

        assertEquals(431, status(answer))
        assertEquals(emptyList<GlassesRequest>(), seen)
    }

    @Test
    fun `refuses what is not an HTTP request`() {
        assertEquals(400, status(exchange(server(), "hello\r\n\r\n".toByteArray())))
    }

    @Test
    fun `gives up on a client that stops sending`() {
        val server = server(readTimeoutMs = 200)
        val started = System.nanoTime()

        val answer = exchange(server, "POST /v1/x HTTP/1.1\r\nContent-Length: 10\r\n\r\n{\"a\"".toByteArray())

        assertTrue(answer, answer.isEmpty() || status(answer) == 408)
        assertTrue((System.nanoTime() - started) / 1_000_000 < 3_000)
        assertEquals(emptyList<GlassesRequest>(), seen)
    }

    @Test
    fun `gives up on a client that sends too slowly, however it trickles`() {
        val server = server(readTimeoutMs = 300)
        val started = System.nanoTime()
        val head = "GET /v1/instances HTTP/1.1\r\nHost: x\r\n\r\n".toByteArray()

        val answer = exchange(server, *head.map { byteArrayOf(it) }.toTypedArray(), pauseMs = 100)

        assertTrue(answer, answer.isEmpty() || status(answer) == 408)
        assertTrue((System.nanoTime() - started) / 1_000_000 < head.size * 100 + 1_000)
        assertEquals(emptyList<GlassesRequest>(), seen)
    }

    @Test
    fun `listens on loopback only`() {
        val server = server()

        assertTrue(server.address!!.isLoopbackAddress)
    }

    @Test
    fun `fails to start when its port is taken, saying so`() {
        ServerSocket(0, 1, InetAddress.getByName("127.0.0.1")).use { taken ->
            val server = GlassesServer(handler = { GlassesResponse(200, emptyMap(), ByteArray(0)) }, port = taken.localPort)
            val failure = runCatching { server.start() }.exceptionOrNull()
            server.stop()

            assertTrue(failure is IOException)
        }
    }

    @Test
    fun `answers nothing that is still arriving when it stops`() {
        val server = server()
        val body = "{\"content\":\"Hi\"}".toByteArray()
        Socket(InetAddress.getLoopbackAddress(), server.boundPort).use { socket ->
            socket.soTimeout = 3_000
            val out = socket.getOutputStream()
            out.write("POST /v1/x HTTP/1.1\r\nContent-Type: application/json\r\nContent-Length: ${body.size}\r\n\r\n".toByteArray())
            out.write(body, 0, 5)
            out.flush()
            Thread.sleep(100)

            server.stop()
            // codeeval-ignore lost-errors/empty-handler: the stopped server may have closed the connection; what it answered is what is checked
            runCatching {
                out.write(body, 5, body.size - 5)
                out.flush()
            }
            // codeeval-ignore lost-errors/error-to-success: a connection the stopped server reset answered nothing, which "" says
            val answer = runCatching { socket.getInputStream().readBytes().toString(Charsets.ISO_8859_1) }.getOrDefault("")

            Thread.sleep(200)
            assertEquals(emptyList<GlassesRequest>(), seen)
            assertTrue(answer, answer.isEmpty())
        }
    }
}

