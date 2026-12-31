package app.shelf.sync;

import android.app.*;
import android.content.*;
import android.media.*;
import android.os.*;
import java.io.*;

/** Optional user-supplied recording; copied into app-only storage, bounded, no internet. */
public final class PrayerAudio extends Service {
    static final int PLAYING=71283, MAX_BYTES=32*1024*1024;
    static File file(Context c){return new File(c.getFilesDir(),"prayer-athan.audio");}
    static void store(Context c,android.net.Uri uri)throws IOException{
        File target=file(c),temp=File.createTempFile("athan-",".tmp",c.getFilesDir());
        try{
            try(InputStream in=c.getContentResolver().openInputStream(uri);OutputStream out=new FileOutputStream(temp)){
                if(in==null)throw new IOException("No audio");
                byte[] buf=new byte[16384];int n,total=0;
                while((n=in.read(buf))!=-1){if((total+=n)>MAX_BYTES)throw new IOException("Maximum 32 MiB");out.write(buf,0,n);}
            }
            MediaMetadataRetriever mm=new MediaMetadataRetriever();
            try{
                mm.setDataSource(temp.getAbsolutePath());String duration=mm.extractMetadata(MediaMetadataRetriever.METADATA_KEY_DURATION);
                long millis=Long.parseLong(duration);
                if(millis<1000||millis>600000||!"yes".equals(mm.extractMetadata(MediaMetadataRetriever.METADATA_KEY_HAS_AUDIO)))throw new IOException("Choose audio between 1 second and 10 minutes");
            }catch(RuntimeException bad){throw new IOException("Unsupported or invalid audio",bad);}finally{try{mm.release();}catch(Exception ignored){}}
            // Atomic rename on same filesystem; no overwrite until fully validated.
            android.system.Os.rename(temp.getAbsolutePath(),target.getAbsolutePath());
        }catch(android.system.ErrnoException bad){throw new IOException("Cannot save audio",bad);}
        finally{temp.delete();}
    }
    MediaPlayer player; AudioManager audio; AudioFocusRequest focus;
    Handler handler=new Handler(Looper.getMainLooper());
    final Runnable timeout=this::stopSelf;
    public IBinder onBind(Intent i){return null;}
    public int onStartCommand(Intent intent,int flags,int id){
        if(intent==null||"stop".equals(intent.getAction())){stopSelf();return START_NOT_STICKY;}
        cleanup();
        PrayerAlerts.channels(this);
        String title=intent.getStringExtra("title"),detail=intent.getStringExtra("detail");
        PendingIntent stop=PendingIntent.getService(this,PLAYING,new Intent(this,PrayerAudio.class).setAction("stop"),PendingIntent.FLAG_IMMUTABLE|PendingIntent.FLAG_UPDATE_CURRENT);
        Notification n=PrayerAlerts.note(this,PrayerAlerts.SILENT,title,detail).setOngoing(true).setAutoCancel(false).addAction(new Notification.Action.Builder(null,"Stop",stop).build()).build();
        startForeground(PLAYING,n);
        if(PrayerAlerts.manager(this).getCurrentInterruptionFilter()!=NotificationManager.INTERRUPTION_FILTER_ALL){stopSelf();return START_NOT_STICKY;}
        try{
            AudioAttributes attr=new AudioAttributes.Builder().setUsage(AudioAttributes.USAGE_NOTIFICATION_EVENT).setContentType(AudioAttributes.CONTENT_TYPE_SPEECH).build();
            audio=getSystemService(AudioManager.class);
            focus=new AudioFocusRequest.Builder(AudioManager.AUDIOFOCUS_GAIN_TRANSIENT_MAY_DUCK).setAudioAttributes(attr).setOnAudioFocusChangeListener(change->{if(change<0)stopSelf();}).build();
            if(audio.requestAudioFocus(focus)!=AudioManager.AUDIOFOCUS_REQUEST_GRANTED)throw new IOException("Audio focus denied");
            player=new MediaPlayer();player.setAudioAttributes(attr);player.setDataSource(file(this).getAbsolutePath());
            player.setOnPreparedListener(MediaPlayer::start);player.setOnCompletionListener(mp->stopSelf());player.setOnErrorListener((mp,what,extra)->{stopSelf();return true;});
            player.prepareAsync();handler.postDelayed(timeout,605000);
        }catch(Exception bad){PrayerAlerts.manager(this).notify(PrayerAlerts.NOTE,PrayerAlerts.note(this,PrayerAlerts.CHANNEL,title,detail).build());stopSelf();}
        return START_NOT_STICKY;
    }
    void cleanup(){handler.removeCallbacks(timeout);if(player!=null){player.release();player=null;}if(audio!=null&&focus!=null){audio.abandonAudioFocusRequest(focus);focus=null;}}
    public void onDestroy(){cleanup();stopForeground(STOP_FOREGROUND_REMOVE);super.onDestroy();}
}
