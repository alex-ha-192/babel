package io.github.alexha192.babel.sync

import android.content.Context
import androidx.work.Constraints
import androidx.work.CoroutineWorker
import androidx.work.ExistingPeriodicWorkPolicy
import androidx.work.ExistingWorkPolicy
import androidx.work.NetworkType
import androidx.work.OneTimeWorkRequestBuilder
import androidx.work.PeriodicWorkRequestBuilder
import androidx.work.WorkManager
import androidx.work.WorkerParameters
import io.github.alexha192.babel.babel
import java.util.concurrent.TimeUnit

/** Sends unsent changes when the app is not open. */
class SyncWorker(context: Context, parameters: WorkerParameters) : CoroutineWorker(context, parameters) {

    override suspend fun doWork(): Result {
        val app = applicationContext.babel
        if (app.database.library().opCount() == 0) return Result.success()
        return if (app.library.sync()) Result.success() else Result.retry()
    }

    companion object {
        private val connected = Constraints.Builder().setRequiredNetworkType(NetworkType.CONNECTED).build()

        /** Every 6 hours while something is waiting. */
        fun schedule(context: Context) {
            WorkManager.getInstance(context).enqueueUniquePeriodicWork(
                "sync-periodic",
                ExistingPeriodicWorkPolicy.KEEP,
                PeriodicWorkRequestBuilder<SyncWorker>(6, TimeUnit.HOURS).setConstraints(connected).build(),
            )
        }

        fun retryWhenConnected(context: Context) {
            WorkManager.getInstance(context).enqueueUniqueWork(
                "sync-on-reconnect",
                ExistingWorkPolicy.KEEP,
                OneTimeWorkRequestBuilder<SyncWorker>().setConstraints(connected).build(),
            )
        }
    }
}
