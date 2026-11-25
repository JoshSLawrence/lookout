# What the mise tasks of every checkout on this machine share: a few slots for
# test suites (mise-tasks/.lib/limit.sh), and a number of its own for each
# linked worktree (worktree_number in mise-tasks/.lib/lookout.sh). Not a task.
#
# Every lock is the kernel's (flock), held by a process of this script's, so
# none outlives it, however it ends. Perl, as macOS has no flock command.
#
#   hold DIR SLOTS WAIT OWNER WHO   take a slot, waiting up to WAIT seconds for
#                                   one, and hold it until process OWNER ends
#   running DIR                     print how many slots are held
#   number DIR KEY FIRST LAST TRY   print the number of the worktree whose Git
#                                   directory is KEY: TRY, or the next one that
#                                   no other worktree has
use strict;
use warnings;
use Fcntl qw(:DEFAULT :flock);
use IO::Handle;
use POSIX qw(strftime);

STDOUT->autoflush(1);
my $command = shift // '';
my %commands = (hold => \&hold, running => \&running, number => \&number);
my $run = $commands{$command} or die "unknown command '$command'\n";
$run->(@ARGV);

# open_file PATH -> a handle to it, made if it isn't there.
sub open_file {
    my ($path) = @_;
    sysopen(my $file, $path, O_RDWR | O_CREAT, 0600) or die "can't open $path: $!\n";
    return $file;
}

# locked PATH -> a handle that holds PATH's lock, once no other process does.
sub locked {
    my $file = open_file(@_);
    until (flock($file, LOCK_EX)) { $!{EINTR} or die "can't lock $_[0]: $!\n" }
    return $file;
}

# slots DIR -> the paths of every slot there has been. A process that runs with
# more of them than this one may hold any.
sub slots {
    my ($dir) = @_;
    opendir(my $d, $dir) or die "can't list $dir: $!\n";
    return map { "$dir/$_" } sort grep { /^slot-[0-9]+$/ } readdir $d;
}

# holders DIR -> what the process that holds each held slot wrote in it.
# Call it only with the lock on DIR, or a slot that it's checking would look
# held to a process that's looking for one.
sub holders {
    my ($dir) = @_;
    my @held;
    for my $path (slots($dir)) {
        my $file = open_file($path);
        next if flock($file, LOCK_SH | LOCK_NB);
        my $who = <$file> // 'a test suite';
        chomp $who;
        push @held, $who;
    }
    return @held;
}

sub running {
    my ($dir) = @_;
    my $lock = locked("$dir/lock");
    print scalar(holders($dir)), "\n";
    return;
}

# hold prints a line when things change, for the task to read: "wait", with the
# seconds waited and who holds the slots, now and then; "held", with how many
# slots are and the ID of this process, which keeps the slot; or "timeout". Only the process that has the queue's lock may take a
# slot, so they go to the tasks in about the order that they came.
sub hold {
    my ($dir, $slots, $wait, $owner, $who) = @_;
    my ($parent, $start, $say_at) = (getppid(), time, 0);
    my $gone = sub { getppid() != $parent || (!kill(0, $owner) && $!{ESRCH}) };
    my $queue = open_file("$dir/queue");
    my $first = flock($queue, LOCK_EX | LOCK_NB);
    my $slot;
    while (1) {
        exit 0 if $gone->();
        my $lock = locked("$dir/lock");
        # In case this one gave up its place when its sleep was cut short.
        $first ||= flock($queue, LOCK_EX | LOCK_NB);
        if ($first) {
            for my $n (1 .. $slots) {
                my $file = open_file("$dir/slot-$n");
                if (flock($file, LOCK_EX | LOCK_NB)) { $slot = $file; last }
            }
        }
        my @held = holders($dir);
        close $lock;
        last if $slot;

        my $waited = time - $start;
        if ($waited >= $wait) {
            print join("\t", 'timeout', $waited, @held), "\n";
            exit 0;
        }
        if ($waited >= $say_at) {
            print join("\t", 'wait', $waited, @held), "\n";
            $say_at = $waited + 60;
        }
        # The first in the queue tries each second. The others wait for it to
        # leave the queue, in the order that they came.
        eval {
            local $SIG{ALRM} = sub { die "time\n" };
            my $left = $wait - $waited;
            my $next = $say_at - $waited;
            alarm($first ? 1 : ($left < $next ? $left : $next) || 1);
            if ($first) { sleep 2 }
            else { $first = flock($queue, LOCK_EX) }
            alarm 0;
        };
    }
    truncate $slot, 0;
    seek $slot, 0, 0;
    $slot->autoflush(1);
    print {$slot} "$who since ", strftime('%H:%M', localtime), "\n";
    close $queue;
    my $lock = locked("$dir/lock");
    print join("\t", 'held', scalar(holders($dir)), $$), "\n";
    close $lock;
    # Nothing may wait for this process to end.
    open STDOUT, '>', '/dev/null' or die "can't open /dev/null: $!\n";
    open STDERR, '>', '/dev/null' or exit 1;
    until ($gone->()) { select(undef, undef, undef, 0.3) }
    return;
}

# number gives each worktree a file, named by its number, that has its Git
# directory's path. Removing the worktree removes that directory, which frees
# the number for another.
sub number {
    my ($dir, $key, $first, $last, $try) = @_;
    my $lock = locked("$dir/lock");
    my $free;
    my $count = $last - $first + 1;
    for my $i (0 .. $count - 1) {
        my $n = $first + ($try - $first + $i) % $count;
        my $has = '';
        if (open my $file, '<', "$dir/$n") {
            $has = <$file> // '';
            chomp $has;
        }
        if ($has eq $key) { print "$n\n"; return }
        $free //= $n unless $has ne '' && -e $has;
    }
    defined $free or die "all $count numbers are taken: remove worktrees that you no longer need with 'git worktree remove'\n";
    open my $file, '>', "$dir/$free" or die "can't write $dir/$free: $!\n";
    print {$file} "$key\n";
    close $file or die "can't write $dir/$free: $!\n";
    print "$free\n";
    return;
}
