package io.github.alexha192.babel

import java.io.File

/** Gradle runs unit tests with the module folder as the working directory. */
val repositoryRoot: File = File("../..").canonicalFile
val moduleRoot: File = File(".").canonicalFile
